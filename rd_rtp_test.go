package main

import (
	"bytes"
	"testing"
)

func BenchmarkRDAssembly(b *testing.B) {
	nal := make([]byte, 16384)
	nal[0] = 0x41
	a := rdRTPAssembler{onFrame: func(_ byte, _ int64, avcc, annex []byte) {
		if len(avcc) != len(nal)+4 || len(annex) != len(avcc) {
			b.Fatal("组帧长度错误")
		}
	}}
	b.ReportAllocs()
	for b.Loop() {
		a.handleNAL(nal)
		a.finishFrame()
	}
}

func TestRDAssembly(t *testing.T) {
	a := rdRTPAssembler{loss: true}
	a.handleNAL([]byte{7, 1, 2, 3})
	a.handleNAL([]byte{8, 4})
	var n int
	var prev int64
	a.onFrame = func(flags byte, pts int64, avcc, annex []byte) {
		n++
		v := byte(1)
		var prefix []byte
		if n == 1 {
			v = 5
			prefix = []byte{0, 0, 0, 1, 7, 1, 2, 3, 0, 0, 0, 1, 8, 4}
		}
		if (flags == rdVideoFlagKey) != (n == 1) || pts <= prev || !bytes.Equal(avcc, []byte{0, 0, 0, 2, v, 9}) || !bytes.Equal(annex, append(prefix, 0, 0, 0, 1, v, 9)) {
			t.Fatalf("帧 %d: %x %x", n, avcc, annex)
		}
		prev = pts
	}
	for _, v := range []byte{1, 5, 1} {
		a.handleNAL([]byte{v, 9})
		a.finishFrame()
	}
	if n != 2 || a.loss || a.dropped != 1 {
		t.Fatal("丢包恢复失败")
	}
}
