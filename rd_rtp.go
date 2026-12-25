package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"time"
)

// rdRTPAssembler 从 ffmpeg 的 RTP/H.264 输出中按 marker 位即时拼出完整访问单元（帧），
// 不再需要等待下一帧的 AUD 才能冲刷上一帧，从而消除一帧编码缓冲延迟。
type rdRTPAssembler struct {
	width  int
	height int

	sps []byte
	pps []byte

	configDirty bool

	// 当前帧
	curAvcc   []byte
	curAnnexB []byte
	keySample []byte // 回调同步消费，下一帧可复用
	isKey     bool
	hasVCL    bool

	rtpTS  uint32
	tsInit bool

	fuBuf    []byte
	fuActive bool

	// 丢包时丢弃非关键帧，直到下一个关键帧恢复
	loss    bool
	lastSeq uint16
	seqInit bool
	lastPTS int64
	// 诊断计数
	lossEvents int64
	dropped    int64
	incomplete int64
	onConfig   func(codec, descB64 string)
	onFrame    func(flags byte, pts int64, avcc, annexb []byte)
}

func (a *rdRTPAssembler) pushPacket(pkt []byte) {
	if len(pkt) < 12 {
		return
	}
	if pkt[0]>>6 != 2 {
		return
	}
	b1 := pkt[1]
	if b1&0x7f != 96 { // 仅处理视频 payload type 96
		return
	}
	marker := b1&0x80 != 0
	seq := binary.BigEndian.Uint16(pkt[2:4])
	ts := binary.BigEndian.Uint32(pkt[4:8])
	hdr := 12 + int(pkt[0]&0x0f)*4
	if b1&0x10 != 0 {
		if len(pkt) < hdr+4 {
			return
		}
		extLen := int(binary.BigEndian.Uint16(pkt[hdr+2:hdr+4])) * 4
		hdr += 4 + extLen
	}
	if hdr >= len(pkt) {
		return
	}

	if a.seqInit && seq != a.lastSeq+1 {
		a.loss = true
		a.lossEvents++
		a.fuActive = false
		a.fuBuf = a.fuBuf[:0]
	}
	a.lastSeq = seq
	a.seqInit = true

	if !a.tsInit {
		a.rtpTS = ts
		a.tsInit = true
	} else if ts != a.rtpTS {
		if a.hasVCL {
			// 上一帧没有收到 marker，视为丢帧
			a.loss = true
			a.incomplete++
			a.resetFrame()
		}
		a.rtpTS = ts
	}

	a.pushPayload(pkt[hdr:])
	if marker {
		a.finishFrame()
	}
}

func (a *rdRTPAssembler) pushPayload(payload []byte) {
	if len(payload) == 0 {
		return
	}
	naluType := payload[0] & 0x1f
	switch {
	case naluType == 24: // STAP-A
		off := 1
		for off+2 <= len(payload) {
			n := int(binary.BigEndian.Uint16(payload[off : off+2]))
			off += 2
			if n <= 0 || off+n > len(payload) {
				break
			}
			a.handleNAL(payload[off : off+n])
			off += n
		}
	case naluType == 28: // FU-A
		if len(payload) < 2 {
			return
		}
		fu := payload[1]
		start := fu&0x80 != 0
		end := fu&0x40 != 0
		if start {
			a.fuBuf = append(a.fuBuf[:0], (payload[0]&0xE0)|(fu&0x1f))
			a.fuActive = true
		}
		if !a.fuActive {
			return
		}
		a.fuBuf = append(a.fuBuf, payload[2:]...)
		if end {
			a.handleNAL(a.fuBuf)
			a.fuActive = false
			a.fuBuf = a.fuBuf[:0]
		}
	default:
		// 单 NAL（1~23）以及 SPS/PPS/SEI 等
		a.handleNAL(payload)
	}
}

func (a *rdRTPAssembler) handleNAL(nal []byte) {
	if len(nal) == 0 {
		return
	}
	switch nal[0] & 0x1f {
	case 7: // SPS
		if !bytes.Equal(a.sps, nal) {
			a.sps = append(a.sps[:0], nal...)
			a.configDirty = true
		}
	case 8: // PPS
		if !bytes.Equal(a.pps, nal) {
			a.pps = append(a.pps[:0], nal...)
			a.configDirty = true
		}
	case 5, 1: // IDR / 非 IDR 切片
		if nal[0]&0x1f == 5 {
			a.isKey = true
		}
		a.hasVCL = true
		var lb [4]byte
		binary.BigEndian.PutUint32(lb[:], uint32(len(nal)))
		a.curAvcc = append(a.curAvcc, lb[:]...)
		a.curAvcc = append(a.curAvcc, nal...)
		a.curAnnexB = append(a.curAnnexB, 0, 0, 0, 1)
		a.curAnnexB = append(a.curAnnexB, nal...)
	default:
		// 忽略 AUD/SEI 等
	}
}

func (a *rdRTPAssembler) resetFrame() {
	a.curAvcc = a.curAvcc[:0]
	a.curAnnexB = a.curAnnexB[:0]
	a.isKey = false
	a.hasVCL = false
	a.fuActive = false
	a.fuBuf = a.fuBuf[:0]
}

func (a *rdRTPAssembler) finishFrame() {
	defer a.resetFrame()
	if !a.hasVCL || len(a.curAvcc) == 0 {
		return
	}
	if a.loss && !a.isKey {
		a.dropped++
		return
	}
	if a.configDirty {
		if len(a.sps) < 4 || len(a.pps) < 1 {
			return
		}
		avcC := rdBuildAvcC(a.sps, a.pps)
		if len(avcC) == 0 {
			return
		}
		a.configDirty = false
		if a.onConfig != nil {
			codec := fmt.Sprintf("avc1.%02X%02X%02X", a.sps[1], a.sps[2], a.sps[3])
			a.onConfig(codec, base64.StdEncoding.EncodeToString(avcC))
		}
	}
	// WebRTC 需要携带 SPS/PPS 的关键帧，这里统一拼成 Annex-B 样本
	sample := a.curAnnexB
	if a.isKey {
		sample = append(a.keySample[:0], 0, 0, 0, 1)
		sample = append(sample, a.sps...)
		sample = append(sample, 0, 0, 0, 1)
		sample = append(sample, a.pps...)
		sample = append(sample, a.curAnnexB...)
		a.keySample = sample
	}
	pts := time.Now().UnixMicro()
	if pts <= a.lastPTS {
		pts = a.lastPTS + 1
	}
	a.lastPTS = pts
	flags := byte(0)
	if a.isKey {
		flags = rdVideoFlagKey
	}
	if a.onFrame != nil {
		a.onFrame(flags, pts, a.curAvcc, sample)
	}
	if a.isKey {
		a.loss = false
	}
}
