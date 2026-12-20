package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLignesTournage(t *testing.T) {
	e := &Episode{Dossier: t.TempDir(), Prises: []Prise{{Nom: "01-ouverture"}}, Captures: []Prise{{Nom: "faite"}, {Nom: "a-faire"}}}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	if err := ecrire(filepath.Join(e.Dossier, "images", "faite.png"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	l := e.lignesTournage()
	if len(l) != 3 || l[0].prise == nil || l[1].capture == nil || l[1].capture.Nom != "a-faire" || l[2].image != "faite.png" {
		t.Fatal(l)
	}
}

func TestApercu(t *testing.T) {
	if _, err := outilChrome(); err != nil {
		t.Skip(err)
	}
	e := &Episode{Dossier: t.TempDir()}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(e.Dossier, "images", "a.html")
	if err := ecrire(page, []byte(`<body><p id=p></p><script>function dessiner(t,d){p.textContent=t/d}</script>`)); err != nil {
		t.Fatal(err)
	}
	video, err := apercu(t.Context(), e, "a.html", 0.2)
	if err != nil {
		t.Fatal(err)
	}
	avant, _ := os.Stat(video)
	if _, err := apercu(t.Context(), e, "a.html", 0.2); err != nil {
		t.Fatal(err)
	}
	if apres, _ := os.Stat(video); !apres.ModTime().Equal(avant.ModTime()) {
		t.Fatal("aperçu refait sans raison")
	}
	plusTard := time.Now().Add(time.Minute)
	_ = os.Chtimes(page, plusTard, plusTard)
	if _, err := apercu(t.Context(), e, "a.html", 0.2); err != nil {
		t.Fatal(err)
	}
	if apres, _ := os.Stat(video); apres.ModTime().Equal(avant.ModTime()) {
		t.Fatal("aperçu pas refait après un changement")
	}
}

// Un vrai appel : EPISODE=/copie/d/un/episode go test -v -run TestVraisVisuels
func TestVraisVisuels(t *testing.T) {
	d := os.Getenv("EPISODE")
	if d == "" {
		t.Skip("EPISODE vide")
	}
	e := &Episode{Dossier: d}
	debut := time.Now()
	reponse, captures, err := creerVisuels(t.Context(), e, "", os.Getenv("DEMANDE"))
	if err != nil {
		t.Fatal(err)
	}
	t.Log(time.Since(debut).Round(time.Second), reponse, captures, e.fichiers("images"), e.fichiers("montage/apercus"))
}
