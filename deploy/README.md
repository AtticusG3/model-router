[Project README](../README.md) › Deploy

# Deploy

> **Last reviewed:** 2026-12-13

Operational files for running `model-router` across the four live nodes (`buster`, `gareths-homelab`, `digger`, `nomad`):

- [`swap-over.md`](swap-over.md): deploy procedure, tracked-vs-live config diff, and upgrade flow.
- [`backends.md`](backends.md): backend runtime layout (environments, torch tracks, weights, ports, and `probe-backend.sh`).
- `model-router*.service`: per-node systemd units.
- `acestep-shim/` and `kitten-tts-shim/`: lightweight Python adapters for ACE-Step (`audio_gen`) and KittenTTS (`speech`).
- `build-sd-server-zimage-ref-patch.sh`: builds `sd-server` with the Z-Image reference PE patch (`third_party/stable-diffusion.cpp/`).
- `stamp-image-caps.py`: stamps `capabilities` onto image stanzas.

The old Python `sd-router-shim` wrapper has been retired: `model-router`'s built-in Go `image_pipeline` handles img2img validation, LoRA warm-up, blocked-card retries, and caption enhancement directly. One-off benchmark/graft scripts and offline `nugget` files were moved to [`archive/`](../archive/README.md) for 90-day retention.

## Tests

```bash
python3 -m unittest discover -s deploy/tests -v
```

## See also

- [Project README](../README.md)
- [Swap-over procedure](swap-over.md)
- [Backends](backends.md)
- [Archive](../archive/README.md)
