package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLireMots(t *testing.T) {
	brut := `{"segments":[{"text":" Je la r","words":[{"word":" Je","start":0,"t_dtw":50},{"word":" la","start":1,"t_dtw":-1},{"word":" r","start":1.2,"t_dtw":130}]},
	{"text":"angé.","words":[{"word":"ang","start":1.4,"t_dtw":140},{"word":"\ufffd.","start":1.5,"t_dtw":150}]}]}`
	mots, err := lireMots([]byte(brut))
	if want := []Mot{{0.5, "Je"}, {1, "la"}, {1.3, "rangé."}}; err != nil || !reflect.DeepEqual(mots, want) {
		t.Fatal(mots, err)
	}
}

func TestRepartir(t *testing.T) {
	l := repartir([][2]float64{{0, 1}, {2, 3}, {5, 6}}, []Mot{{1.9, "a"}, {2.5, "b"}, {5.2, "c"}})
	if len(l) != 2 || l[0].texte() != "a b" || l[1].texte() != "c" {
		t.Fatal(l)
	}
}

func TestCorrigerEtGrouper(t *testing.T) {
	mots := corriger([]Mot{{1, "Avec"}, {2, "Song"}, {3, "Surf,"}, {4, "voilà"}}, []Correction{{"song surf", "SongSurf"}, {"", "x"}})
	if len(mots) != 3 || mots[1] != (Mot{2, "SongSurf,"}) {
		t.Fatal(mots)
	}
	if g := grouper(mots); len(g) != 2 || (Phrase{Mots: g[0]}).texte() != "Avec SongSurf," {
		t.Fatal(g)
	}
}

func TestRaccourcir(t *testing.T) {
	p := Phrase{1, 5, []Mot{{1.1, "Un"}, {2, "moment"}, {3, "intéressant"}, {4, "lors"}}}
	q, ok := raccourcir(p, "Moment intéressant.")
	if !ok || q.texte() != "Un moment intéressant" || q.Fin != 3.78 || len(p.Mots) != 4 {
		t.Fatal(q, ok)
	}
	if _, ok := raccourcir(p, "absent"); ok {
		t.Fatal("accepté à tort")
	}
	if q, ok := raccourcir(p, "lors"); !ok || q.Fin != 5 {
		t.Fatal(q)
	}
}

func TestCommencerEtVitesse(t *testing.T) {
	p := Phrase{1, 5, []Mot{{1.1, "euh"}, {2, "Un"}, {3, "moment"}}}
	q, ok := commencer(p, "un moment")
	if !ok || q.Debut != 1.98 || q.texte() != "Un moment" {
		t.Fatal(q, ok)
	}
	if _, ok := commencer(p, "absent"); ok {
		t.Fatal("accepté à tort")
	}
	e := &Episode{}
	l := decouper(e, map[string][]Phrase{"a.wav": {p}}, Decoupage{Plans: []Plan{{Prise: "a.wav", Phrases: []int{1}, Vitesse: 1.1}}})
	if l[0].images != 116 { // (5,16 - 0,9) / 1,1 x 30
		t.Fatal(l[0].images)
	}
}

// Une page réelle, dessinée par le navigateur ; sautée s'il manque.
func TestAnimation(t *testing.T) {
	if _, err := outilChrome(); err != nil {
		t.Skip(err)
	}
	e := &Episode{Dossier: t.TempDir()}
	sortie := filepath.Join(e.Dossier, "a.mp4")
	if err := filmerPage(context.Background(), e, `<body><p id=p></p><script>function dessiner(t,d){p.textContent=t/d}</script>`, sortie, 30); err != nil {
		t.Fatal(err)
	}
	if s, err := os.Stat(sortie); err != nil || s.Size() == 0 {
		t.Fatal("vidéo vide")
	}
	if err := filmerPage(context.Background(), e, `<body>`, sortie, 3); err == nil || !strings.Contains(err.Error(), "dessiner") {
		t.Fatal(err)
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
	if verifierMiniature(e, Miniature{Titre: "a", Image: "images/../../x.png"}) == nil {
		t.Fatal("image acceptée à tort")
	}
	if err := dessinerMiniature(context.Background(), e, Miniature{Titre: "L'été <b>", SousTitre: "100 % simple"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(e.cheminMiniature()); err != nil || !strings.HasPrefix(string(b), "\x89PNG") {
		t.Fatal("pas de PNG", err)
	}
}

func TestVerifierEtSousTitres(t *testing.T) {
	e := &Episode{Dossier: t.TempDir()}
	voix := map[string][]Phrase{"a.wav": {{1, 2, []Mot{{1.2, "Bonjour."}}}, {3, 4, []Mot{{3.1, "{Salut}"}}}}}
	bon := Decoupage{Plans: []Plan{{Prise: "a.wav", Phrases: []int{2}}, {Prise: "a.wav", Phrases: []int{1}, SousTitre: "Traduit"}}}
	if err := verifier(e, voix, bon); err != nil {
		t.Fatal(err)
	}
	for _, p := range []Plan{{Prise: "a.wav", Phrases: []int{3}}, {Prise: "b.wav", Phrases: []int{1}}, {Prise: "a.wav", Phrases: []int{1}, Image: "/etc/passwd"}, {Prise: "a.wav"}} {
		if verifier(e, voix, Decoupage{Plans: []Plan{p}}) == nil {
			t.Fatal("accepté à tort :", p)
		}
	}
	s := sousTitres(decouper(e, voix, bon), bon)
	if !strings.Contains(s, "0:00:00.00,0:00:01.27,Grand,(Salut)") || !strings.Contains(s, "0:00:01.27,0:00:02.53,Voix,Traduit") || strings.Contains(s, "Bonjour") {
		t.Fatal(s)
	}
}

// EPISODE=dossier go test -run Reel -v : monte un vrai épisode.
func TestReel(t *testing.T) {
	d := os.Getenv("EPISODE")
	if d == "" {
		t.Skip()
	}
	e := &Episode{Dossier: d}
	if brut, err := os.ReadFile(filepath.Join(d, "episode.json")); err == nil {
		if err := json.Unmarshal(brut, e); err != nil {
			t.Fatal(err)
		}
	}
	if r := os.Getenv("RETOURS"); r != "" {
		e.Echanges = append(e.Echanges, Replique{DeMoi: true, Texte: r})
	}
	r, err := monter(context.Background(), e, e.Version+1, os.Getenv("RETOURS"), os.Getenv("REPONSES"))
	t.Log(r.nouvelle, err, "\n"+r.texte)
	if r.attente != nil { // pour la suite : REPONSES=… avec le même épisode
		e.Attente = r.attente
		_ = e.sauver()
	}
	if err != nil {
		t.Fatal(err)
	}
}
