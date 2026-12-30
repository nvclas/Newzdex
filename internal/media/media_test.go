package media

import (
	"os"
	"reflect"
	"testing"
)

// Both samples were made with ffmpeg and cut off after the header, just like the
// first article of an upload.
func TestRealFiles(t *testing.T) {
	cases := map[string]Info{
		"clip.mkv": {6, 1280, 720, "H.264", []Track{{"AC-3", 6, "ger"}, {"AAC", 1, "eng"}}},
		"clip.mp4": {4, 640, 360, "H.264", []Track{{"AAC", 1, "fre"}}},
	}
	for name, want := range cases {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := Probe(data); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n  got  %+v\n  want %+v", name, got, want)
		}
	}
	if info, ok := Probe([]byte("\x1a\x45\xdf\xa3")); ok {
		t.Errorf("empty header yields %+v", info)
	}
}

func TestDamagedLanguages(t *testing.T) {
	for code, want := range map[string]string{"ger": "ger", "de-DE": "de-DE", "ger\x00": "ger", "g\x00er": "ger", "\x00\x01\xff": "",
		"und": "", "und\x00": "", "": ""} {
		if got := language(code); got != want {
			t.Errorf("%q: %q", code, got)
		}
	}
}

func FuzzProbe(f *testing.F) {
	for _, name := range []string{"clip.mkv", "clip.mp4"} {
		data, _ := os.ReadFile("testdata/" + name)
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if info, _ := Probe(data); info.Seconds < 0 || info.Width < 0 || info.Height < 0 {
			t.Fatalf("%+v", info)
		}
	})
}
