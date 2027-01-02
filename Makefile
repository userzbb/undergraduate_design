# Top-level Make targets for Zynq Audio Studio.
#
# Host scripts (scripts/*.ps1, scripts/build-board.sh) plus CI artifact
# downloads into build/. Every download target removes its destination
# directory before downloading, so re-running replaces old artifacts.
#
# Run `make` or `make help` for the target list.

GH ?= gh
PWSH ?= pwsh
VIVADO ?= vivado
BUILD_DIR ?= build
BRANCH ?= main

BOARD ?= 192.168.7.2
BOARD_USER ?= amd-edf
NODED_BIN ?= dist/audio-noded
PRESET ?= bypass
DEPLOY_ARGS ?=
E2E_ARGS ?=

.DEFAULT_GOAL := help
.PHONY: help build build-board pl vivado sim verify verify-sim verify-board deploy e2e \
        download download-client download-hardware download-image \
        clean clean-client clean-hardware clean-image clean-sim clean-pl clean-vivado \
        clean-dist clean-wails clean-board

help:
	@echo "Build / verify (host scripts):"
	@echo "  build              Windows client + audio-e2e (scripts/build.ps1)"
	@echo "  build-board        cross-build audio-noded linux/arm into the layer (scripts/build-board.sh)"
	@echo "  pl (alias vivado)  create build/vivado project + synth/impl/bitstream/XSA (hardware/bd/rebuild.tcl)"
	@echo "  sim                XSim audio_ctrl gate (scripts/sim-pl.ps1)"
	@echo "  verify             Go tests + frontend build (scripts/verify.ps1)"
	@echo "  verify-sim         verify + XSim gate (verify.ps1 -RunSim)"
	@echo "  verify-board       verify + board acceptance (verify.ps1 -RunBoard)"
	@echo "  deploy             copy audio-noded to the board (BOARD, BOARD_USER, NODED_BIN)"
	@echo "  e2e                board UDP acceptance run (BOARD, PRESET, E2E_ARGS)"
	@echo ""
	@echo "CI artifacts (newest successful run on $(BRANCH)):"
	@echo "  download           client + hardware + image"
	@echo "  download-client    ci.yml artifact -> $(BUILD_DIR)/client/"
	@echo "  download-hardware  build-hardware.yml artifacts -> $(BUILD_DIR)/hardware/"
	@echo "  download-image     build-image.yml artifact -> $(BUILD_DIR)/image/"
	@echo ""
	@echo "Clean (default clean removes all; clean-<name> removes one output):"
	@echo "  clean              all of the clean-* targets below"
	@echo "  clean-client       $(BUILD_DIR)/client/"
	@echo "  clean-hardware     $(BUILD_DIR)/hardware/"
	@echo "  clean-image        $(BUILD_DIR)/image/"
	@echo "  clean-sim          $(BUILD_DIR)/sim/"
	@echo "  clean-pl           $(BUILD_DIR)/vivado/ (alias clean-vivado)"
	@echo "  clean-dist         dist/"
	@echo "  clean-wails        cmd/audio-link/build/"
	@echo "  clean-board        staged layer binary audio-noded"

build:
	$(PWSH) -NoProfile -File scripts/build.ps1

build-board:
	bash scripts/build-board.sh

pl:
	$(VIVADO) -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream

vivado: pl

sim:
	$(PWSH) -NoProfile -File scripts/sim-pl.ps1

verify:
	$(PWSH) -NoProfile -File scripts/verify.ps1

verify-sim:
	$(PWSH) -NoProfile -File scripts/verify.ps1 -RunSim

verify-board:
	$(PWSH) -NoProfile -File scripts/verify.ps1 -RunBoard

deploy:
	$(PWSH) -NoProfile -File scripts/deploy-board.ps1 -Board "$(BOARD)" -User "$(BOARD_USER)" -Binary "$(NODED_BIN)" $(DEPLOY_ARGS)

e2e:
	$(PWSH) -NoProfile -File scripts/e2e-board.ps1 -Board "$(BOARD)" -Preset "$(PRESET)" $(E2E_ARGS)

download: download-client download-hardware download-image

download-client:
	@run=$$($(GH) run list --workflow=ci.yml --branch $(BRANCH) --status success --limit 1 --json databaseId --jq '.[0].databaseId'); \
	if [ -z "$$run" ]; then echo "error: no successful ci.yml run on $(BRANCH)" >&2; exit 1; fi; \
	echo "ci.yml run $$run -> $(BUILD_DIR)/client"; \
	rm -rf "$(BUILD_DIR)/client" && mkdir -p "$(BUILD_DIR)/client" && \
	$(GH) run download "$$run" --name audio-link-windows --dir "$(BUILD_DIR)/client"

download-hardware:
	@run=$$($(GH) run list --workflow=build-hardware.yml --branch $(BRANCH) --status success --limit 1 --json databaseId --jq '.[0].databaseId'); \
	if [ -z "$$run" ]; then echo "error: no successful build-hardware.yml run on $(BRANCH)" >&2; exit 1; fi; \
	echo "build-hardware.yml run $$run -> $(BUILD_DIR)/hardware"; \
	rm -rf "$(BUILD_DIR)/hardware" && mkdir -p "$(BUILD_DIR)/hardware" && \
	$(GH) run download "$$run" --dir "$(BUILD_DIR)/hardware"

download-image:
	@run=$$($(GH) run list --workflow=build-image.yml --branch $(BRANCH) --status success --limit 1 --json databaseId --jq '.[0].databaseId'); \
	if [ -z "$$run" ]; then echo "error: no successful build-image.yml run on $(BRANCH)" >&2; exit 1; fi; \
	art=$$($(GH) api "repos/{owner}/{repo}/actions/runs/$$run/artifacts" --jq '[.artifacts[] | select(.name | startswith("audio-edf-"))][0].name'); \
	if [ -z "$$art" ]; then echo "error: build-image.yml run $$run has no audio-edf-* artifact" >&2; exit 1; fi; \
	echo "build-image.yml run $$run artifact $$art -> $(BUILD_DIR)/image"; \
	rm -rf "$(BUILD_DIR)/image" && mkdir -p "$(BUILD_DIR)/image" && \
	$(GH) run download "$$run" --name "$$art" --dir "$(BUILD_DIR)/image" && \
	if [ -f "$(BUILD_DIR)/image/SHA256SUMS" ] && command -v sha256sum >/dev/null 2>&1; then \
		cd "$(BUILD_DIR)/image" && sha256sum -c SHA256SUMS; \
	fi

clean: clean-client clean-hardware clean-image clean-sim clean-pl \
       clean-dist clean-wails clean-board
	rm -rf "$(BUILD_DIR)"

clean-client:
	rm -rf "$(BUILD_DIR)/client"

clean-hardware:
	rm -rf "$(BUILD_DIR)/hardware"

clean-image:
	rm -rf "$(BUILD_DIR)/image"

clean-sim:
	rm -rf "$(BUILD_DIR)/sim"

clean-pl:
	rm -rf "$(BUILD_DIR)/vivado"

clean-vivado: clean-pl

clean-dist:
	rm -rf dist

clean-wails:
	rm -rf cmd/audio-link/build

clean-board:
	rm -f linux/image/meta-audio/recipes-apps/audio-noded/files/audio-noded
