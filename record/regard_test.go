package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func episodeEssai(t *testing.T) *Episode {
	t.Helper()
	e := &Episode{Dossier: t.TempDir()}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	return e
}

func fabriquer(t *testing.T, args ...string) {
	t.Helper()
	if _, err := commandeFfmpeg(t.Context(), args...); err != nil {
		t.Fatal(err)
	}
}

func TestVues(t *testing.T) {
	e := episodeEssai(t)
	fabriquer(t, "-f", "lavfi", "-i", "testsrc=s=600x2400", "-frames:v", "1", filepath.Join(e.Dossier, "images", "longue.png"))
	fabriquer(t, "-f", "lavfi", "-i", "testsrc=s=320x240:d=3", filepath.Join(e.Dossier, "images", "film.mp4"))
	l := vues(t.Context(), e)
	if !strings.Contains(l, "(600x2400)") || !strings.Contains(l, "longue.png-3.jpg (y de 2160 à 2400)") || !strings.Contains(l, "vidéo de 3 s, 320x240") {
		t.Fatal(l)
	}
	if n := len(e.fichiers("montage/vues")); n != 4 {
		t.Fatal(n, e.fichiers("montage/vues"))
	}
}

func TestZone(t *testing.T) {
	for _, z := range [][]int{{0, 0, 300, 300}, {}} {
		if err := verifierZone("zone", z, 1000, 1000); err != nil {
			t.Error(err)
		}
	}
	for _, z := range [][]int{{0, 0, 300}, {900, 0, 300, 300}, {-1, 0, 300, 300}, {0, 0, 50, 50}} {
		if verifierZone("zone", z, 1000, 1000) == nil {
			t.Error("acceptée à tort :", z)
		}
	}
}

// Monte une petite vidéo : une zone d'image, une zone de vidéo, puis le visage.
func TestAssemblerZones(t *testing.T) {
	if _, err := outilChrome(); err != nil {
		t.Skip(err)
	}
	e := episodeEssai(t)
	fabriquer(t, "-f", "lavfi", "-i", "testsrc=s=640x360:d=8", "-f", "lavfi", "-i", "sine=d=8", "-shortest", filepath.Join(e.Dossier, "prises", "a.mkv"))
	fabriquer(t, "-f", "lavfi", "-i", "testsrc=s=800x1600", "-frames:v", "1", filepath.Join(e.Dossier, "images", "i.png"))
	fabriquer(t, "-f", "lavfi", "-i", "testsrc=s=1280x720:d=4", filepath.Join(e.Dossier, "images", "v.mp4"))
	voix := map[string][]Phrase{"a.mkv": {{4, 4.5, []Mot{{4.1, "Un"}}}, {5, 5.5, []Mot{{5.1, "deux"}}}, {6, 6.5, []Mot{{6.1, "trois"}}}}}
	d := Decoupage{Plans: []Plan{
		{Prise: "a.mkv", Phrases: []int{1}, Image: "images/i.png", Zone: []int{100, 100, 400, 400}, ZoneFin: []int{100, 900, 400, 400}},
		{Prise: "a.mkv", Phrases: []int{2}, Image: "images/v.mp4", Zone: []int{0, 0, 640, 360}, Depart: 1},
		{Prise: "a.mkv", Phrases: []int{3}}}}
	if err := verifier(e, voix, d); err != nil {
		t.Fatal(err)
	}
	if _, err := assembler(t.Context(), e, voix, d, 1); err != nil {
		t.Fatal(err)
	}
	p, err := relire(t.Context(), e, voix, d, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer p.jeter()
	if !strings.Contains(p.texte, "planche-1.jpg") || !strings.Contains(p.texte, "plan 3") {
		t.Fatal(p.texte)
	}
	if garder := os.Getenv("GARDER"); garder != "" {
		brut, _ := os.ReadFile(filepath.Join(p.dossier, "planche-1.jpg"))
		_ = os.WriteFile(garder, brut, 0o644)
	}
	d.Plans[2].Zone = []int{0, 0, 300, 300}
	if verifier(e, voix, d) == nil {
		t.Fatal("zone acceptée sur le visage")
	}
}
