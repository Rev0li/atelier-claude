# claude-record

Un réalisateur à côté de toi pendant que tu travailles avec Claude Code, du carnet d'idées à la vidéo validée.

```bash
./install.sh --record   # à la racine du dépôt
claude-record
```

| Étape | Ce qui se passe |
|---|---|
| 1 Carnet | après chaque réponse de la session suivie, il note des idées et capture parfois le terminal |
| 2 Écriture | il propose des angles, pose ses questions, écrit le script avec toi |
| 3 Tournage | tu filmes à la webcam (`f`) ou tu déposes tes fichiers dans `prises/` ; la liste se coche |
| 4 Montage | il monte une version avec ffmpeg, tu donnes tes retours, il recommence |
| 5 Validé | rien n'est publié |

`tab` et `maj+tab` changent d'étape. La souris marche aussi. Claude n'est appelé que dans les étapes 1, 2 et 4.

## Filmer

`f` ouvre le cadrage : rien n'est enregistré avant `entrée`, puis trois secondes de compte à rebours. L'aperçu est en miroir et montre le cadre vertical du montage ; `v` le masque pendant la prise. `m` change de micro, `+` et `-` règlent son volume, `r` redresse l'image si la webcam est posée sur le côté. Une prise dont le nom contient « voix » n'enregistre que le son.

Refaire une prise garde la précédente dans `prises/anciennes/`. Les réglages sont dans `~/.config/claude-record.json`.

## Un épisode

Un dossier dans `~/Videos/montage` : `episode.json` (état), `carnet.md` (copie lisible), `script.md` (modifiable à la main), `images/`, `prises/`, `montage/`.

## Tes consignes

Écris dans `~/.claude/realisateur.md` à qui tu parles, ton objectif et ce que tu ne veux pas montrer. Le fichier est facultatif, relu à chaque appel, et ne fait pas partie du dépôt.

## Le code

| Fichier | Rôle |
|---|---|
| `consignes.md` | les règles générales du réalisateur (recompiler après modification) |
| `claude.go` | les appels à `claude -p` et la consigne de chaque étape |
| `suivi.go` | lecture de l'historique de Claude Code, captures |
| `filmer.go`, `ecran_film.go` | la webcam, le micro, l'aperçu et leur écran |
| `episode.go` | les fichiers d'un épisode |
| `tui.go` | l'interface |

Prévu pour Linux avec Hyprland (captures : `hyprctl` et `grim`). Il faut Go, `claude`, `ffmpeg` (version complète pour les vidéos de téléphone), `mpv` et `pactl`.

Les appels des étapes 1 et 2 n'ont aucun outil. Le montage peut seulement lancer `ffmpeg` et `ffprobe`, lire, et écrire des fichiers.
