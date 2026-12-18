package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Un navigateur sans fenêtre dessine les animations, image par image. On lui
// parle par --remote-debugging-pipe : du JSON séparé par des octets nuls.

type chrome struct {
	cmd     *exec.Cmd
	ecrit   *os.File
	lit     *bufio.Reader
	lu      *os.File
	profil  string
	numero  int
	session string
}

func outilChrome() (string, error) {
	if c := lireReglages().Chrome; c != "" {
		return c, nil
	}
	if l, _ := filepath.Glob(filepath.Join(maison(), ".cache/ms-playwright/chromium_headless_shell-*/*/chrome-headless-shell")); len(l) > 0 {
		return l[len(l)-1], nil
	}
	for _, c := range []string{"chromium", "chromium-browser", "google-chrome"} {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("aucun Chromium trouvé pour dessiner les animations (« chrome » dans %s)", cheminReglages())
}

func lancerChrome(ctx context.Context, largeur, hauteur int) (*chrome, error) {
	outil, err := outilChrome()
	if err != nil {
		return nil, err
	}
	profil, err := os.MkdirTemp("", "claude-record-chrome-")
	if err != nil {
		return nil, err
	}
	lecture, versChrome, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	deChrome, ecriture, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// Aucun réseau : la page vient de Claude, elle n'a rien à charger dehors.
	cmd := exec.CommandContext(ctx, outil, "--headless", "--remote-debugging-pipe", "--disable-gpu", "--no-first-run",
		"--hide-scrollbars", "--user-data-dir="+profil, "--host-resolver-rules=MAP * ~NOTFOUND", "--proxy-server=127.0.0.1:9",
		fmt.Sprintf("--window-size=%d,%d", largeur, hauteur), "about:blank")
	cmd.ExtraFiles = []*os.File{lecture, ecriture}
	err = cmd.Start()
	lecture.Close()
	ecriture.Close()
	c := &chrome{cmd: cmd, ecrit: versChrome, lu: deChrome, lit: bufio.NewReaderSize(deChrome, 1<<20), profil: profil}
	if err != nil {
		versChrome.Close()
		deChrome.Close()
		os.RemoveAll(profil)
		return nil, err
	}
	_ = deChrome.SetReadDeadline(time.Now().Add(3 * time.Minute))
	var cible struct{ TargetId string }
	var session struct{ SessionId string }
	if err = c.appeler("Target.createTarget", map[string]any{"url": "about:blank"}, &cible); err == nil {
		err = c.appeler("Target.attachToTarget", map[string]any{"targetId": cible.TargetId, "flatten": true}, &session)
		c.session = session.SessionId
	}
	if err == nil {
		err = c.appeler("Emulation.setDeviceMetricsOverride", map[string]any{"width": largeur, "height": hauteur, "deviceScaleFactor": 1, "mobile": false}, nil)
	}
	if err != nil {
		c.fermer()
		return nil, err
	}
	return c, nil
}

func (c *chrome) fermer() {
	_ = c.cmd.Process.Kill()
	_ = c.cmd.Wait()
	c.ecrit.Close()
	c.lu.Close()
	os.RemoveAll(c.profil)
}

func (c *chrome) appeler(methode string, params map[string]any, dest any) error {
	c.numero++
	m := map[string]any{"id": c.numero, "method": methode, "params": params}
	if c.session != "" {
		m["sessionId"] = c.session
	}
	brut, _ := json.Marshal(m)
	if _, err := c.ecrit.Write(append(brut, 0)); err != nil {
		return fmt.Errorf("navigateur : %w", err)
	}
	for {
		ligne, err := c.lit.ReadBytes(0)
		if err != nil {
			return fmt.Errorf("navigateur : %w", err)
		}
		var r struct {
			Id     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if json.Unmarshal(ligne[:len(ligne)-1], &r) != nil || r.Id != c.numero {
			continue // un événement, pas notre réponse
		}
		if r.Error != nil {
			return fmt.Errorf("navigateur : %s", r.Error.Message)
		}
		if dest == nil {
			return nil
		}
		return json.Unmarshal(r.Result, dest)
	}
}

// js exécute du code dans la page et attend sa fin.
func (c *chrome) js(code string) error {
	var r struct {
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	err := c.appeler("Runtime.evaluate", map[string]any{"expression": code, "awaitPromise": true, "timeout": 10000}, &r)
	if err == nil && r.ExceptionDetails != nil {
		return fmt.Errorf("erreur dans la page : %s %s", r.ExceptionDetails.Text, tronquer(r.ExceptionDetails.Exception.Description, 300))
	}
	return err
}

func (c *chrome) ouvrirPage(html string) error {
	var a struct {
		FrameTree struct{ Frame struct{ Id string } }
	}
	if err := c.appeler("Page.getFrameTree", map[string]any{}, &a); err != nil {
		return err
	}
	if err := c.appeler("Page.setDocumentContent", map[string]any{"frameId": a.FrameTree.Frame.Id, "html": html}, nil); err != nil {
		return err
	}
	return c.js(`(async()=>{await document.fonts.ready;await Promise.all([...document.images].map(i=>i.decode().catch(()=>{throw new Error("image illisible")})));
if(typeof dessiner!=="function")throw new Error("la fonction dessiner(t, duree) manque")})()`)
}

// photographier écrit l'image de l'instant t (JPEG).
func (c *chrome) photographier(w io.Writer, t, duree float64) error {
	if err := c.js(fmt.Sprintf("dessiner(%.4f,%.4f)", t, duree)); err != nil {
		return err
	}
	brut, err := c.capturer(map[string]any{"format": "jpeg", "quality": 95})
	if err == nil {
		_, err = w.Write(brut)
	}
	return err
}

func (c *chrome) capturer(format map[string]any) ([]byte, error) {
	var r struct{ Data string }
	if err := c.appeler("Page.captureScreenshot", format, &r); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(r.Data)
}
