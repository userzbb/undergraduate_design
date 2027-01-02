# Staged KWS model directory

Do not commit model binaries here. `scripts/build-board.sh` copies the
repository's `models/kws/` files into this directory before bitbake, and the
recipe installs them to `/usr/share/audio-noded/models/kws/`.

This README is ignored by the recipe copy check: the recipe only installs
model files when `model.json` is present in this directory, and otherwise
warns that `models/kws` was not staged.
