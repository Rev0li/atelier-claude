package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Le monteur n'entend pas : on lui donne le texte de chaque prise, découpé aux
// silences. Tout se passe sur la machine, avec whisper.cpp.

type Mot struct {
	T     float64 `json:"t"`
	Texte string  `json:"texte"`
}

// Phrase est un morceau de parole entre deux silences.
type Phrase struct {
	Debut float64 `json:"debut"`
	Fin   float64 `json:"fin"`
	Mots  []Mot   `json:"mots"`
}

func (p Phrase) texte() string {
	var l []string
	for _, m := range p.Mots {
		l = append(l, m.Texte)
	}
	return strings.Join(l, " ")
}

type paroles struct {
	Empreinte string   `json:"empreinte"` // taille et date de la prise
	Phrases   []Phrase `json:"phrases"`
}

func commandeFfmpeg(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "ffmpeg", append([]string{"-hide_banner", "-nostdin", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		l := strings.Split(strings.TrimSpace(string(out)), "\n")
		return "", fmt.Errorf("ffmpeg : %s", tronquer(strings.Join(l[max(len(l)-3, 0):], " "), 300))
	}
	return string(out), nil
}

// transcrire rend les phrases de chaque prise parlée, et garde le résultat dans
// montage/ tant que la prise ne change pas.
func transcrire(ctx context.Context, e *Episode) (map[string][]Phrase, error) {
	res := map[string][]Phrase{}
	var w *whisper
	defer func() {
		if w != nil {
			w.arreter()
		}
	}()
	for _, f := range e.fichiers("prises") {
		chemin := filepath.Join(e.Dossier, "prises", f)
		s, err := os.Stat(chemin)
		if err != nil {
			return nil, err
		}
		empreinte := fmt.Sprintf("%d-%d", s.Size(), s.ModTime().UnixNano())
		cache := filepath.Join(e.Dossier, "montage", "paroles-"+f+".json")
		var p paroles
		if brut, err := os.ReadFile(cache); err == nil && json.Unmarshal(brut, &p) == nil && p.Empreinte == empreinte {
			res[f] = p.Phrases
			continue
		}
		p = paroles{Empreinte: empreinte}
		if zones, wav := zonesDeParole(ctx, e, chemin); len(zones) > 0 {
			if w == nil {
				if w, err = lancerWhisper(ctx); err != nil {
					return nil, err
				}
			}
			mots, err := w.mots(ctx, wav)
			_ = os.Remove(wav)
			if err != nil {
				return nil, fmt.Errorf("transcription de %s : %w", f, err)
			}
			p.Phrases = repartir(zones, mots)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		brut, _ := json.Marshal(p)
		if err := ecrire(cache, brut); err != nil {
			return nil, err
		}
		res[f] = p.Phrases
	}
	return res, nil
}

var (
	finSilence   = regexp.MustCompile(`silence_end: ([\d.]+)`)
	debutSilence = regexp.MustCompile(`silence_start: (-?[\d.]+)`)
	volumeMax    = regexp.MustCompile(`max_volume: (-?[\d.]+)`)
	dureeSon     = regexp.MustCompile(`Duration: (\d+):(\d+):([\d.]+)`)
)

func nombre(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

// zonesDeParole rend les intervalles sonores et une copie du son pour whisper.
// Rien si la prise est muette ou ne contient que le bruit de la pièce.
func zonesDeParole(ctx context.Context, e *Episode, chemin string) ([][2]float64, string) {
	wav := filepath.Join(e.Dossier, "montage", ".son-"+filepath.Base(chemin)+".wav")
	if _, err := commandeFfmpeg(ctx, "-i", chemin, "-vn", "-ac", "1", "-ar", "16000", wav); err != nil {
		return nil, ""
	}
	// Les 2,5 premières secondes sont le « ploc » du micro et le compte à rebours.
	saut := "2.5"
	if estEcran(chemin) {
		saut = "0"
	}
	v, err := commandeFfmpeg(ctx, "-ss", saut, "-i", wav, "-af", "highpass=f=90,volumedetect", "-f", "null", "-")
	m := volumeMax.FindStringSubmatch(v)
	if err != nil || m == nil || nombre(m[1]) < -30 {
		_ = os.Remove(wav)
		return nil, ""
	}
	seuil := math.Max(nombre(m[1])-28, -42)
	s, err := commandeFfmpeg(ctx, "-i", wav, "-af", fmt.Sprintf("highpass=f=90,silencedetect=n=%.1fdB:d=0.35", seuil), "-f", "null", "-")
	if err != nil {
		_ = os.Remove(wav)
		return nil, ""
	}
	total := 0.0
	if d := dureeSon.FindStringSubmatch(s); d != nil {
		total = nombre(d[1])*3600 + nombre(d[2])*60 + nombre(d[3])
	}
	var zones [][2]float64
	debut, parle := 0.0, true
	for _, l := range strings.Split(s, "\n") {
		if x := debutSilence.FindStringSubmatch(l); x != nil && parle {
			if t := nombre(x[1]); t > debut {
				zones = append(zones, [2]float64{debut, t})
			}
			parle = false
		} else if x := finSilence.FindStringSubmatch(l); x != nil {
			debut, parle = nombre(x[1]), true
		}
	}
	if parle && total > debut {
		zones = append(zones, [2]float64{debut, total})
	}
	return zones, wav
}

// repartir range chaque mot dans la zone sonore la plus proche. Une zone sans
// mot (souffle, clic, clavier) disparaît.
func repartir(zones [][2]float64, mots []Mot) []Phrase {
	l := make([]Phrase, len(zones))
	for i, z := range zones {
		l[i] = Phrase{Debut: z[0], Fin: z[1]}
	}
	for _, m := range mots {
		proche, ecart := -1, math.Inf(1)
		for i, z := range zones {
			if d := math.Max(math.Max(z[0]-m.T, m.T-z[1]), 0); d < ecart {
				proche, ecart = i, d
			}
		}
		if proche >= 0 {
			l[proche].Mots = append(l[proche].Mots, m)
		}
	}
	var res []Phrase
	for _, p := range l {
		if len(p.Mots) > 0 {
			res = append(res, p)
		}
	}
	return res
}

// ---- whisper.cpp -----------------------------------------------------------

type whisper struct {
	cmd *exec.Cmd
	url string
}

func (w *whisper) arreter() {
	_ = w.cmd.Process.Kill()
	_ = w.cmd.Wait()
}

// outilWhisper cherche le serveur et son modèle : réglages, PATH, puis local-ai.
func outilWhisper() (string, string, error) {
	r := lireReglages()
	base := filepath.Join(maison(), "dev", "outils", "local-ai")
	if r.Whisper == "" {
		if c, err := exec.LookPath("whisper-server"); err == nil {
			r.Whisper = c
		} else {
			r.Whisper = filepath.Join(base, "whisper.cpp", "build", "bin", "whisper-server")
		}
	}
	if r.ModeleWhisper == "" {
		if l, _ := filepath.Glob(filepath.Join(base, "models", "ggml-*.bin")); len(l) > 0 {
			r.ModeleWhisper = l[0]
		}
	}
	for _, f := range []string{r.Whisper, r.ModeleWhisper} {
		if _, err := os.Stat(f); err != nil {
			return "", "", fmt.Errorf("whisper-server ou son modèle est introuvable (« whisper » et « modele_whisper » dans %s)", cheminReglages())
		}
	}
	return r.Whisper, r.ModeleWhisper, nil
}

var quantifie = regexp.MustCompile(`-q\d.*$`)

func lancerWhisper(ctx context.Context) (*whisper, error) {
	serveur, modele, err := outilWhisper()
	if err != nil {
		return nil, err
	}
	// ggml-large-v3-turbo-q5_0.bin → large.v3.turbo, le nom attendu par --dtw,
	// qui donne l'instant exact de chaque mot.
	nom := strings.TrimPrefix(strings.TrimSuffix(filepath.Base(modele), ".bin"), "ggml-")
	nom = strings.ReplaceAll(quantifie.ReplaceAllString(nom, ""), "-", ".")
	port := strconv.Itoa(portLibre())
	cmd := exec.CommandContext(ctx, serveur, "-m", modele, "--host", "127.0.0.1", "--port", port, "-l", "fr", "-nfa", "--dtw", nom)
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(serveur))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	w := &whisper{cmd, "http://127.0.0.1:" + port}
	for range 120 {
		if r, err := http.Get(w.url); err == nil {
			r.Body.Close()
			return w, nil
		}
		select {
		case <-ctx.Done():
			w.arreter()
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	w.arreter()
	return nil, fmt.Errorf("whisper-server ne démarre pas")
}

func (w *whisper) mots(ctx context.Context, wav string) ([]Mot, error) {
	son, err := os.ReadFile(wav)
	if err != nil {
		return nil, err
	}
	var corps bytes.Buffer
	f := multipart.NewWriter(&corps)
	for k, v := range map[string]string{"response_format": "verbose_json", "language": "fr", "temperature": "0"} {
		_ = f.WriteField(k, v)
	}
	p, _ := f.CreateFormFile("file", "prise.wav")
	_, _ = p.Write(son)
	_ = f.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", w.url+"/inference", &corps)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", f.FormDataContentType())
	rep, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer rep.Body.Close()
	brut, err := io.ReadAll(rep.Body)
	if err != nil {
		return nil, err
	}
	return lireMots(brut)
}

// lireMots recolle les morceaux de mots de whisper : un mot commence par une
// espace. Le texte vient des segments, car un accent peut être coupé en deux.
func lireMots(brut []byte) ([]Mot, error) {
	var r struct {
		Segments []struct {
			Text  string
			Words []struct {
				Word  string
				Start float64
				Dtw   float64 `json:"t_dtw"`
			}
		}
	}
	if err := json.Unmarshal(brut, &r); err != nil {
		return nil, fmt.Errorf("réponse de whisper illisible")
	}
	var mots []Mot
	var tout strings.Builder
	for _, s := range r.Segments {
		tout.WriteString(s.Text)
		for _, m := range s.Words {
			if len(mots) > 0 && !strings.HasPrefix(m.Word, " ") {
				mots[len(mots)-1].Texte += m.Word
				continue
			}
			t := m.Start
			if m.Dtw > 0 {
				t = m.Dtw / 100
			}
			mots = append(mots, Mot{t, strings.TrimSpace(m.Word)})
		}
	}
	if propres := strings.Fields(tout.String()); len(propres) == len(mots) {
		for i := range mots {
			mots[i].Texte = propres[i]
		}
	}
	return mots, nil
}
