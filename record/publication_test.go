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
	if m.allerEtape(etapeFini) == nil || !strings.Contains(m.occupe, "la description et trois idées de miniature") {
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

func TestChoixMiniature(t *testing.T) {
	e := &Episode{Dossier: t.TempDir(), Etape: etapeFini, Version: 1}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	_ = ecrire(e.cheminMiniature(), []byte("ancienne"))
	m := nouveauModele()
	m.voix, m.ep, m.ecran, m.sel = false, e, ecranEpisode, ligneMiniature
	if e.phaseMiniature() != dessinee || m.touche(versTouche("i")) == nil {
		t.Fatal("une miniature sans idées doit pouvoir en demander")
	}
	m.Update(msgPublication{ep: e, idees: []IdeeMiniature{{Titre: "un"}, {Titre: "deux", Photos: []string{"toi, surpris"}}, {Titre: "trois"}}})
	if v := m.View(); e.phaseMiniature() != aChoisir || !strings.Contains(v, "Idée 3") || !strings.Contains(v, "toi, surpris") {
		t.Fatal(v)
	}
	if m.touche(versTouche("2")) != nil || e.phaseMiniature() != aDessiner || m.occupe != "" {
		t.Fatal("choisir ne doit rien dessiner encore")
	}
	if b, _ := os.ReadFile(filepath.Join(e.Dossier, "montage", "miniature-precedente.png")); string(b) != "ancienne" {
		t.Fatal("ancienne miniature perdue")
	}
	_ = ecrire(filepath.Join(e.Dossier, "photos", "moi.jpg"), []byte("x"))
	if v := m.View(); !strings.Contains(v, "moi.jpg") || !strings.Contains(v, "Dessiner") {
		t.Fatal(v)
	}
	if m.touche(versTouche("enter")) == nil || m.occupe != "prépare la miniature" {
		t.Fatal(m.occupe)
	}
}

// Une photo de téléphone est rangée couchée, avec une note qui dit de la tourner.
func TestRedresser(t *testing.T) {
	e := &Episode{Dossier: t.TempDir()}
	if err := e.preparer(); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(e.Dossier, "montage", "visages"), 0o755)
	photo := filepath.Join(e.Dossier, "photos", "moi.jpg")
	if _, err := commandeFfmpeg(t.Context(), "-f", "lavfi", "-i", "color=red:s=400x200", "-frames:v", "1", "-update", "1", photo); err != nil {
		t.Skip(err)
	}
	brut, _ := os.ReadFile(photo)
	exif := "\xff\xe1\x00\x22Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"
	if err := os.WriteFile(photo, []byte(string(brut[:2])+exif+string(brut[2:])), 0o644); err != nil {
		t.Fatal(err)
	}
	propre, err := redresser(t.Context(), e, "moi.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if l, h := taille(filepath.Join(e.Dossier, propre)); l != 200 || h != 400 {
		t.Fatal(l, h)
	}
	if v, err := vue(t.Context(), e, propre); err != nil {
		t.Fatal(v, err)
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
	for nom, l := range map[string]int{"Description": ligneDescription, "Miniature": ligneMiniature, "Idees": ligneIdees} {
		t.Run(nom, func(t *testing.T) {
			t.Parallel()
			if err := preparer(t.Context(), e, os.Getenv("RETOURS"), []int{l}); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(e.cheminDescription())
			t.Log("\n"+string(b), e.IdeesMiniature)
		})
	}
}
