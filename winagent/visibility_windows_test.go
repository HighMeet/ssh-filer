package main

import (
	"encoding/json"
	"testing"
)

func TestWinBackgroundQuality(t *testing.T) {
	for name, original := range winPresets {
		var cmd inputCmd
		if err := json.Unmarshal([]byte(`{"type":"quality","action":"background","preset":"`+name+`"}`), &cmd); err != nil {
			t.Fatal(err)
		}
		bg := winStreamPreset(cmd)
		if !bg.Background || bg.Name != name || bg.FPS <= 0 || bg.FPS >= original.FPS || bg.Quality != original.Quality {
			t.Fatalf("background: %+v", bg)
		}
		cmd.Action = ""
		if got := winStreamPreset(cmd); got != original {
			t.Fatalf("foreground: %+v, want %+v", got, original)
		}
	}
}
