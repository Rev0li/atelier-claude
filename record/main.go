// claude-record : un réalisateur à côté de toi, du carnet d'idées à la vidéo validée.
//
//	claude-record                   ouvre l'interface
//	claude-record --modele haiku    change le modèle (sonnet par défaut)
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var modele_ = "sonnet"

func main() {
	flag.StringVar(&modele_, "modele", modele_, "modèle Claude utilisé par le réalisateur")
	flag.Parse()
	// Couleurs fixes, comme claude-voix : certains terminaux ne disent pas leur fond.
	lipgloss.SetHasDarkBackground(true)
	m := nouveauModele()
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	m.arreter()
	if m.occupe != "" {
		time.Sleep(500 * time.Millisecond) // le temps que le signal d'arrêt parte
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "claude-record :", err)
		os.Exit(1)
	}
}
