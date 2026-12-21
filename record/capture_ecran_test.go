package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestZonePaire(t *testing.T) {
	if z, err := zonePaire("-5,31 801x601"); err != nil || z != "-5,31 800x600" {
		t.Fatal(z, err)
	}
	for _, s := range []string{"", "1,2 20x20"} {
		if _, err := zonePaire(s); err == nil {
			t.Fatal(s)
		}
	}
}

// L'écran garde son image et son propre son, cadré sur la zone et jamais rogné.
func TestMontageEcran(t *testing.T) {
	e := &Episode{Dossier: t.TempDir()}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	prise := "ecran-101010.mkv"
	if _, err := commandeFfmpeg(t.Context(), "-f", "lavfi", "-i", "testsrc=s=1280x720:r=30:d=3", "-f", "lavfi", "-i", "sine=d=3",
		filepath.Join(e.Dossier, "prises", prise)); err != nil {
		t.Skip(err)
	}
	voix := map[string][]Phrase{prise: {{Debut: 0.5, Fin: 2, Mots: []Mot{{Texte: "bonjour", T: 0.6}}}}}
	d := Decoupage{Plans: []Plan{{Prise: prise, Phrases: []int{1}, Vitesse: 1.1, Zone: []int{100, 100, 600, 400}},
		{Prise: prise, Phrases: []int{1}}, {Prise: prise, Phrases: []int{1}, Image: "prises/" + prise}}}
	if err := verifier(e, voix, d); err != nil {
		t.Fatal(err)
	}
	if l := e.lignesTournage(); len(l) != 1 || l[0].ecran != prise {
		t.Fatal(l)
	}
	for i, m := range decouper(e, voix, d) {
		sortie := filepath.Join(e.Dossier, "montage", fmt.Sprintf("m%d.mkv", i))
		if _, err := commandeFfmpeg(t.Context(), m.arguments(sortie)...); err != nil {
			t.Fatal(i, err)
		}
		if l, h := taille(sortie); l != 1080 || h != 1920 || dureeVideo(sortie) < float64(m.images)/ips-0.05 {
			t.Fatal(i, l, h, dureeVideo(sortie))
		}
	}
	d.Plans[0].Zone = []int{1000, 100, 600, 400}
	if verifier(e, voix, d) == nil {
		t.Fatal("zone hors de l'écran acceptée")
	}
}

// Un vrai enregistrement : ECRAN=1 go test -v -run TestVraiEcran, pendant que le PC parle.
func TestVraiEcran(t *testing.T) {
	if os.Getenv("ECRAN") == "" {
		t.Skip("ECRAN vide")
	}
	e := &Episode{Dossier: t.TempDir()}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	f, err := lancerFilmEcran(e, "0,0 960x540")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(9 * time.Second)
	if err := f.arreter(); err != nil {
		t.Fatal(err)
	}
	voix, err := transcrire(t.Context(), e)
	if err != nil {
		t.Fatal(err)
	}
	nom := filepath.Base(f.fichier)
	for _, p := range voix[nom] {
		t.Logf("%.1f-%.1f %s", p.Debut, p.Fin, p.texte())
	}
	if len(voix[nom]) == 0 {
		t.Fatal("aucune parole entendue, durée", dureeVideo(f.fichier))
	}
	d := Decoupage{Plans: []Plan{{Prise: nom, Phrases: []int{1}}}}
	duree, err := assembler(t.Context(), e, voix, d, 1)
	t.Log(duree, err)
	if err != nil {
		t.Fatal(err)
	}
	if s := os.Getenv("SORTIE"); s != "" {
		b, _ := os.ReadFile(filepath.Join(e.Dossier, "montage", "v1.mp4"))
		_ = os.WriteFile(s, b, 0o644)
	}
}
