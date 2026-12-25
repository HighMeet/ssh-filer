package main

import (
	"encoding/json"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// rdRTCPeer 是被控端上的 WebRTC 直连会话：视频通过 RTP/UDP 直连浏览器，输入通过 DataChannel 回传。
type rdRTCPeer struct {
	pc    *webrtc.PeerConnection
	track *webrtc.TrackLocalStaticSample
}

type rdRTCSignal struct {
	Type      string          `json:"type"`
	Action    string          `json:"action"`
	SDP       json.RawMessage `json:"sdp"`
	Candidate json.RawMessage `json:"candidate"`
}

type rtcSessionDesc struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
}

func (a *rdAgent) handleRTCSignal(line []byte) {
	var sig rdRTCSignal
	if err := json.Unmarshal(line, &sig); err != nil {
		return
	}
	switch sig.Action {
	case "offer":
		var offer rtcSessionDesc
		if err := json.Unmarshal(sig.SDP, &offer); err != nil || offer.SDP == "" {
			return
		}
		a.startRTC(offer)
	case "candidate":
		a.rtcMu.Lock()
		peer := a.rtc
		a.rtcMu.Unlock()
		if peer == nil {
			return
		}
		var cand webrtc.ICECandidateInit
		if err := json.Unmarshal(sig.Candidate, &cand); err == nil {
			_ = peer.pc.AddICECandidate(cand)
		}
	case "close":
		a.closeRTC()
	}
}

func (a *rdAgent) rtcFail(msg string) {
	a.writeJSON(map[string]any{"type": "rtc", "action": "state", "state": "failed", "message": msg})
}

func (a *rdAgent) startRTC(offer rtcSessionDesc) {
	a.closeRTC()

	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		a.rtcFail("初始化编解码器失败：" + err.Error())
		return
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m))
	cfg := webrtc.Configuration{}
	for _, s := range rdLoadAgentICEServers() {
		cfg.ICEServers = append(cfg.ICEServers, webrtc.ICEServer{
			URLs:       s.URLs,
			Username:   s.Username,
			Credential: s.Credential,
		})
	}
	pc, err := api.NewPeerConnection(cfg)
	if err != nil {
		a.rtcFail("创建 WebRTC 会话失败：" + err.Error())
		return
	}
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypeH264,
		ClockRate: 90000,
	}, "video", "filebridge")
	if err != nil {
		_ = pc.Close()
		a.rtcFail("创建视频轨道失败：" + err.Error())
		return
	}
	peer := &rdRTCPeer{pc: pc, track: track}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		a.writeJSON(map[string]any{"type": "rtc", "action": "candidate", "candidate": c.ToJSON()})
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateConnected:
			a.rtcActive.Store(true)
			a.writeJSON(map[string]any{"type": "rtc", "action": "state", "state": "connected"})
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateClosed:
			a.rtcActive.Store(false)
			state := "failed"
			if st == webrtc.PeerConnectionStateDisconnected {
				state = "disconnected"
			}
			a.writeJSON(map[string]any{"type": "rtc", "action": "state", "state": state})
		}
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != "input" && dc.Label() != "input-reliable" {
			return
		}
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			var cmd rdInputCmd
			if json.Unmarshal(msg.Data, &cmd) != nil {
				return
			}
			if cmd.Type == "input" {
				a.handleInput(cmd)
			}
		})
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.SDP}); err != nil {
		_ = pc.Close()
		a.rtcFail("处理 WebRTC offer 失败：" + err.Error())
		return
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		_ = pc.Close()
		a.rtcFail("添加视频轨道失败：" + err.Error())
		return
	}
	// 持续读取 RTCP（RR/PLI/NACK），避免缓冲增长
	go func() {
		for {
			if _, _, rerr := sender.ReadRTCP(); rerr != nil {
				return
			}
		}
	}()
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		_ = pc.Close()
		a.rtcFail("创建 WebRTC answer 失败：" + err.Error())
		return
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		_ = pc.Close()
		a.rtcFail("设置 WebRTC answer 失败：" + err.Error())
		return
	}

	a.rtcMu.Lock()
	a.rtc = peer
	a.rtcMu.Unlock()

	a.writeJSON(map[string]any{
		"type":   "rtc",
		"action": "answer",
		"sdp":    map[string]string{"type": "answer", "sdp": pc.LocalDescription().SDP},
	})
}

func (a *rdAgent) closeRTC() {
	a.rtcActive.Store(false)
	a.rtcMu.Lock()
	peer := a.rtc
	a.rtc = nil
	a.rtcMu.Unlock()
	if peer != nil && peer.pc != nil {
		_ = peer.pc.Close()
	}
}

// sendRTCFrame 在直连可用时把编码帧交给 WebRTC 视频轨道；返回 true 表示已发送（不必再走 SSH 中继）。
func (a *rdAgent) sendRTCFrame(annexb []byte, duration time.Duration) bool {
	if !a.rtcActive.Load() || len(annexb) == 0 {
		return false
	}
	a.rtcMu.Lock()
	peer := a.rtc
	a.rtcMu.Unlock()
	if peer == nil || peer.track == nil {
		return false
	}
	if err := peer.track.WriteSample(media.Sample{Data: annexb, Duration: duration}); err != nil {
		return false
	}
	return true
}
