package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNouveauxTours(t *testing.T) {
	lignes := []string{
		`{"type":"user","origin":{"kind":"human"},"message":{"content":"corrige le bug"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Je regarde."}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"description":"Liste"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":"fichier absent"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"C'est corrigé.\n\n---\n\nDétails"}]}}`,
		`{"type":"system","subtype":"turn_duration","timestamp":"2026-12-20T09:49:29.429Z"}`,
		`{"type":"user","origin":{"kind":"human"},"message":{"content":"en cours"}}`,
	}
	f := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(f, []byte(strings.Join(lignes, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := toursEnAttente(f, 0); n != 1 {
		t.Fatal(n)
	}
	texte, n, position, err := nouveauxTours(f, 0)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	for _, voulu := range []string{"Lui : corrige le bug", "ÉCHEC", "Claude : C'est corrigé."} {
		if !strings.Contains(texte, voulu) {
			t.Error("manque", voulu, "dans", texte)
		}
	}
	for _, refus := range []string{"Je regarde", "Liste", "Détails", "en cours"} {
		if strings.Contains(texte, refus) {
			t.Error("en trop :", refus)
		}
	}
	if n := toursEnAttente(f, position); n != 0 {
		t.Fatal("reste", n)
	}
}

// Une vraie session : HISTORIQUE=….jsonl go test -v -run TestVraiCarnet
func TestVraiCarnet(t *testing.T) {
	f := os.Getenv("HISTORIQUE")
	if f == "" {
		t.Skip("HISTORIQUE vide")
	}
	texte, n, _, err := nouveauxTours(f, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(n, "échanges,", len([]rune(texte)), "caractères,", toursEnAttente(f, 0), "en attente")
	if os.Getenv("APPEL") == "" {
		return
	}
	idees, err := chercherIdees(t.Context(), &Episode{Dossier: t.TempDir()}, texte)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range idees {
		t.Log(i.Heure, i.Titre, "|", i.Quoi)
	}
}
