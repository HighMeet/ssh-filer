package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestRDBackgroundQuality(t *testing.T) {
	for name, original := range rdPresets {
		t.Run(name, func(t *testing.T) {
			var cmd rdInputCmd
			if err := json.Unmarshal([]byte(`{"type":"quality","action":"background","preset":"`+name+`"}`), &cmd); err != nil {
				t.Fatal(err)
			}
			bg := rdStreamPreset(cmd)
			if !bg.Background || bg.Name != name || bg.FPS <= 0 || bg.FPS >= original.FPS || bg.BitrateKbps >= original.BitrateKbps {
				t.Fatalf("background: %+v", bg)
			}
			args := rdBuildEncodeArgs(":0", 640, 480, 640, 480, bg, rdEncoderCandidate{Kind: rdEncX264}, 1234)
			if !strings.Contains(strings.Join(args, " "), "-framerate "+strconv.Itoa(bg.FPS)+" ") {
				t.Fatal(args)
			}
			if got := rdStreamPreset(rdInputCmd{Type: "quality", Preset: name}); got != original {
				t.Fatalf("foreground: %+v, want %+v", got, original)
			}
		})
	}
}

func TestRDStatsQueueCoalesce(t *testing.T) {
	a := &rdAgent{statsCh: make(chan []byte, 1)}
	for i := 0; i < 100; i++ {
		a.queueStats(map[string]any{"type": "stats", "n": i})
	}
	if len(a.statsCh) != 1 {
		t.Fatalf("pending stats=%d, want one", len(a.statsCh))
	}
	var got struct {
		N int `json:"n"`
	}
	if err := json.Unmarshal(<-a.statsCh, &got); err != nil || got.N != 99 {
		t.Fatalf("latest stats=%+v err=%v", got, err)
	}
}

func TestRDHighFpsPresets(t *testing.T) {
	for name, fps := range map[string]int{"fps90": 90, "fps120": 120} {
		t.Run(name, func(t *testing.T) {
			p, ok := rdPresets[name]
			if !ok || p.FPS != fps || p.BitrateKbps <= 0 || p.MaxWidth <= 0 {
				t.Fatalf("%s: %+v", name, p)
			}
			args := rdBuildEncodeArgs(":0", 1280, 720, 1280, 720, p, rdEncoderCandidate{Kind: rdEncX264}, 1234)
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "-framerate "+strconv.Itoa(fps)+" ") {
				t.Fatal(args)
			}
			for _, want := range []string{"sliced-threads=1", "sync-lookahead=0", "rc-lookahead=0", "bframes=0"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("missing %s: %s", want, joined)
				}
			}
			for _, want := range []string{"-thread_queue_size 1", "-flush_packets 1", "-fflags nobuffer", "-flags low_delay", "-g " + strconv.Itoa(fps) + " "} {
				if !strings.Contains(joined, want) {
					t.Fatalf("missing %s: %s", want, joined)
				}
			}
			if strings.Contains(joined, "-g "+strconv.Itoa(fps*2)+" ") {
				t.Fatalf("gop 仍为 2 秒: %s", joined)
			}
		})
	}
}
