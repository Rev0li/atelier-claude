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
| 3 Tournage | la liste des prises se coche quand les fichiers arrivent dans `prises/` |
| 4 Montage | il monte une version avec ffmpeg, tu donnes tes retours, il recommence |
| 5 Validé | rien n'est publié |

`tab` et `maj+tab` changent d'étape. La souris marche aussi. Claude n'est appelé que dans les étapes 1, 2 et 4.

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
| `episode.go` | les fichiers d'un épisode |
| `tui.go` | l'interface |

Prévu pour Linux avec Hyprland (captures : `hyprctl` et `grim`). Il faut Go, `claude` et `ffmpeg`.

Les appels des étapes 1 et 2 n'ont aucun outil. Le montage peut seulement lancer `ffmpeg` et `ffprobe`, lire, et écrire des fichiers.
