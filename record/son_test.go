package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Une maison de test, avec une petite bibliothèque.
func bibliotheque(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	for _, f := range []string{"musiques/posee.wav", "bruitages/pop.wav", "bruitages/clic.wav", "bruitages/notes.txt"} {
		c := filepath.Join(dossierSons(), f)
		if err := os.MkdirAll(filepath.Dir(c), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(c, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSons(t *testing.T) {
	bibliotheque(t)
	if s := texteSons(); !strings.Contains(s, "musiques : posee\nbruitages : clic, pop") {
		t.Fatal(s)
	}
	// deux plans : le premier dure 1 s ; le second commence par « bonjour » à 0,5 s de son début
	l := []morceau{
		{plan: 0, images: 30, vitesse: 1},
		{plan: 1, images: 60, vitesse: 1, debut: 2, phrase: Phrase{Mots: []Mot{{2.5, "Bonjour,"}, {3, "toi"}}}},
	}
	if v, ok := instant(l, 2, "bonjour"); !ok || v != 1.5 {
		t.Fatal(v, ok)
	}
	if v, ok := instant(l, 2, ""); !ok || v != 1 {
		t.Fatal(v, ok)
	}
	bon := Decoupage{Musique: Musique{Nom: "posee", Jusqua: 2}, Bruitages: []Bruitage{{Son: "pop", Plan: 2, Mot: "toi", Decalage: 0.25}}}
	if err := verifierSons(l, bon); err != nil {
		t.Fatal(err)
	}
	for _, d := range []Decoupage{
		{Musique: Musique{Nom: "rock"}},
		{Musique: Musique{Nom: "posee", Volume: 9}},
		{Musique: Musique{Nom: "posee", Jusqua: 3}},
		{Bruitages: []Bruitage{{Son: "notes", Plan: 1}}},
		{Bruitages: []Bruitage{{Son: "pop", Plan: 2, Mot: "salut"}}},
		{Bruitages: []Bruitage{{Son: "pop", Plan: 5}}},
	} {
		if verifierSons(l, d) == nil {
			t.Fatal("accepté à tort :", d)
		}
	}
	entrees, f := mixage(l, bon, 3)
	if len(entrees) != 6 || !strings.Contains(f, "atrim=0:1.000") || !strings.Contains(f, "adelay=delays=2250:all=1") ||
		!strings.Contains(f, "amix=inputs=3") || !strings.HasSuffix(f, "[a]") {
		t.Fatal(entrees, f)
	}
	if e, f := mixage(l, Decoupage{}, 3); e != nil || f != "[voix]anull[a]" {
		t.Fatal(e, f)
	}
}

func TestRetenir(t *testing.T) {
	bibliotheque(t)
	if err := retenir([]string{"  musique   posée ", ""}); err != nil {
		t.Fatal(err)
	}
	if err := retenir([]string{"garder les clins d'œil"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cheminAppris())
	if s := string(b); !strings.HasPrefix(s, enteteAppris) || !strings.Contains(s, "- musique posée (") || strings.Count(s, "\n- ") != 2 {
		t.Fatal(s)
	}
	if !strings.Contains(consignes(), "SES GOÛTS APPRIS") {
		t.Fatal("goûts absents des consignes")
	}
}
