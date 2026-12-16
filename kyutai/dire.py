"""Génère un WAV par voix Kyutai à partir d'un texte, et mesure le temps.

Usage : dire.py texte.txt dossier_sortie voix1 [voix2 ...]
Une voix = chemin relatif dans le dépôt HF kyutai/tts-voices.
"""
import os
import sys
import time
from pathlib import Path

import numpy as np
import sphn
import torch
from moshi.models.loaders import CheckpointInfo
from moshi.models.tts import DEFAULT_DSM_TTS_REPO, TTSModel


def main() -> None:
    texte = Path(sys.argv[1]).read_text(encoding="utf-8").strip()
    sortie = Path(sys.argv[2])
    sortie.mkdir(parents=True, exist_ok=True)
    voix = sys.argv[3:]

    t0 = time.time()
    tts = TTSModel.from_checkpoint_info(
        CheckpointInfo.from_hf_repo(DEFAULT_DSM_TTS_REPO), n_q=32, temp=0.6, device="cuda",
        dtype=getattr(torch, os.environ.get("KYUTAI_DTYPE", "bfloat16")),
    )
    print(f"modèle chargé en {time.time() - t0:.1f} s", flush=True)

    entries = tts.prepare_script([texte], padding_between=1)
    for v in voix:
        cond = tts.make_condition_attributes([tts.get_voice_path(v)], cfg_coef=2.0)
        t0 = time.time()
        result = tts.generate([entries], [cond])
        gen = time.time() - t0
        with tts.mimi.streaming(1), torch.no_grad():
            pcm = np.concatenate(
                [
                    np.clip(tts.mimi.decode(f[:, 1:, :]).cpu().numpy()[0, 0], -1, 1)
                    for f in result.frames[tts.delay_steps :]
                ]
            )
        duree = len(pcm) / tts.mimi.sample_rate
        nom = Path(v).name.split(".")[0] + ".wav"
        sphn.write_wav(str(sortie / nom), pcm, tts.mimi.sample_rate)
        print(f"{nom} : {duree:.1f} s d'audio en {gen:.1f} s", flush=True)
    print(f"VRAM max : {torch.cuda.max_memory_allocated() / 2**30:.2f} Go", flush=True)


if __name__ == "__main__":
    main()
