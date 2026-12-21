package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestResumeAncienScript(t *testing.T) {
	e := &Episode{Dossier: t.TempDir()}
	if filepath.Base(e.cheminResume()) != "resume.md" {
		t.Fatal(e.cheminResume())
	}
	_ = ecrire(filepath.Join(e.Dossier, "script.md"), []byte("ancien"))
	if e.resume() != "ancien" {
		t.Fatal("le script d'un ancien épisode est perdu")
	}
	_ = ecrire(filepath.Join(e.Dossier, "resume.md"), []byte("neuf"))
	if e.resume() != "neuf" {
		t.Fatal(e.resume())
	}
}

func TestEtapeValidee(t *testing.T) {
	e := &Episode{Dossier: t.TempDir(), Titre: "essai", Etape: etapeMontage, Version: 1}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	m := nouveauModele()
	m.voix, m.ep, m.ecran = false, e, ecranEpisode
	if m.allerEtape(etapeFini) == nil || !strings.Contains(m.occupe, "la description et la miniature") {
		t.Fatal("rien n'est préparé à la validation :", m.occupe)
	}
	m.Update(msgPublication{ep: e})
	_ = ecrire(e.cheminDescription(), []byte("Mon titre\n"))
	_ = ecrire(e.cheminMiniature(), []byte("x"))
	if m.preparerPublication() != nil {
		t.Fatal("refait ce qui existe déjà")
	}
	m.touche(tea.KeyMsg{Type: tea.KeyDown})
	if v := m.View(); !strings.Contains(v, "Mon titre") || !strings.Contains(v, "Copier") {
		t.Fatal(v)
	}
	m.touche(versTouche("r"))
	m.saisie.SetValue("plus court")
	if m.touche(versTouche("enter")) == nil || m.occupe != "prépare la description" {
		t.Fatal("changement pas demandé :", m.occupe)
	}
}

func TestMiniature(t *testing.T) {
	if _, err := outilChrome(); err != nil {
		t.Skip(err)
	}
	e := &Episode{Dossier: t.TempDir()}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	if err := photographierMiniature(t.Context(), e, "<body>L'été</body>", e.cheminMiniature()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(e.cheminMiniature()); err != nil || !strings.HasPrefix(string(b), "\x89PNG") {
		t.Fatal(err)
	}
}

// De vrais appels, en parallèle : EPISODE=/copie/d/un/episode go test -v -timeout 50m -run TestVraiePublication
func TestVraiePublication(t *testing.T) {
	d := os.Getenv("EPISODE")
	if d == "" {
		t.Skip("EPISODE vide")
	}
	var e *Episode
	for _, x := range listerEpisodesDans(filepath.Dir(d)) {
		if x.Dossier == d {
			e = x
		}
	}
	if e == nil {
		t.Fatal("aucun épisode dans", d)
	}
	t.Run("resume", func(t *testing.T) {
		t.Parallel()
		copie := *e
		copie.Discussion = nil
		r, err := discuter(t.Context(), &copie, "")
		t.Log(r.Reponse, "\n"+r.Resume, r.Prises, err)
	})
	for _, l := range []int{ligneDescription, ligneMiniature} {
		t.Run(lignesFini[l], func(t *testing.T) {
			t.Parallel()
			if err := preparer(t.Context(), e, os.Getenv("RETOURS"), []int{l}); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(e.cheminDescription())
			t.Log("\n" + string(b))
		})
	}
}
