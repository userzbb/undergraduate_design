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

TAG ?=
HARDWARE_RUN ?=
NOTES ?=
CHANGELOG ?= CHANGELOG.md
BOARD ?= 192.168.7.2
BOARD_USER ?= amd-edf
NODED_BIN ?= dist/audio-noded
PRESET ?= bypass
DEPLOY_ARGS ?=
E2E_ARGS ?=

.DEFAULT_GOAL := help
.PHONY: help build build-board hw-hls pl vivado sim sim-hw-dsp verify verify-sim verify-board deploy e2e \
        download download-client download-hardware download-image \
        release release-client release-hardware release-image release-notes \
        clean clean-client clean-hardware clean-image clean-sim clean-pl clean-vivado \
        clean-dist clean-wails clean-board

help:
	@echo "Build / verify (host scripts):"
	@echo "  build              Windows client + audio-e2e (scripts/build.ps1)"
	@echo "  build-board        cross-build audio-noded linux/arm into the layer (scripts/build-board.sh)"
	@echo "  hw-hls             Vitis HLS core csim + csynth + IP export (hardware/rtl/hw_dsp/build_hls.ps1 -Flow all)"
	@echo "  pl (alias vivado)  hw-hls, then build/vivado project + synth/impl/bitstream/XSA (hardware/bd/rebuild.tcl)"
	@echo "  sim                XSim audio_ctrl + audio_dsp wrapper protocol gates"
	@echo "  sim-hw-dsp         XSim audio_dsp wrapper protocol gate (scripts/sim-hw-dsp-wrap.ps1)"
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
	@echo "Release (set TAG=vX.Y.Z; workflows build and upload assets to the release):"
	@echo "  release            full release: client + hardware + image, waited in order, all assets in one GitHub Release"
	@echo "  release-client     hosted release-client.yml -> exe + installer + SHA256SUMS.txt"
	@echo "  release-hardware   build-hardware.yml with release_tag -> XSA/reports/SDT"
	@echo "  release-image      build-image.yml with release_tag + HARDWARE_RUN (default: newest build-hardware run) -> .wic.xz/BOOT.BIN/SHA256SUMS"
	@echo "  release-notes      set release body from CHANGELOG.md section for TAG, or override NOTES=<markdown file>"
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

hw-hls:
	$(PWSH) -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow all

pl: hw-hls
	$(VIVADO) -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream

vivado: pl

sim:
	$(PWSH) -NoProfile -File scripts/sim-pl.ps1
	$(PWSH) -NoProfile -File scripts/sim-hw-dsp-wrap.ps1

sim-hw-dsp:
	$(PWSH) -NoProfile -File scripts/sim-hw-dsp-wrap.ps1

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

release:
	@test -n "$(TAG)" || { echo "error: set TAG=vX.Y.Z" >&2; exit 1; }
	@set -e; \
	gh="$(GH)"; branch="$(BRANCH)"; tag="$(TAG)"; \
	log() { echo "$$*" >&2; }; \
	dispatch_wait() { \
		wf="$$1"; shift; \
		before=$$("$$gh" run list --workflow="$$wf" --branch "$$branch" --limit 1 --json databaseId --jq '.[0].databaseId' 2>/dev/null || true); \
		"$$gh" workflow run "$$wf" --ref "$$branch" "$$@" >/dev/null; \
		run=""; \
		for i in $$(seq 1 30); do \
			id=$$("$$gh" run list --workflow="$$wf" --branch "$$branch" --limit 1 --json databaseId --jq '.[0].databaseId'); \
			if [ -n "$$id" ] && [ "$$id" != "$$before" ]; then run="$$id"; break; fi; \
			sleep 2; \
		done; \
		if [ -z "$$run" ]; then echo "error: could not resolve new $$wf run id" >&2; exit 1; fi; \
		log "  $$wf run $$run ..."; \
		"$$gh" run watch "$$run" --exit-status --interval 20 >/dev/null || { echo "error: $$wf run $$run failed: $$gh run view $$run" >&2; exit 1; }; \
		echo "$$run"; \
	}; \
	hr="$(HARDWARE_RUN)"; \
	log "release $(TAG): 1/3 client"; \
	dispatch_wait release-client.yml -f tag="$$tag" >/dev/null; \
	if [ -n "$$hr" ]; then \
		log "release $(TAG): 2/3 reuse hardware run $$hr (build-hardware not dispatched; hardware assets not uploaded)"; \
	else \
		log "release $(TAG): 2/3 hardware"; \
		hr=$$(dispatch_wait build-hardware.yml -f release_tag="$$tag"); \
		log "  hardware run $$hr"; \
	fi; \
	log "release $(TAG): 3/3 image (hardware_run_id=$$hr)"; \
	dispatch_wait build-image.yml -f release_tag="$$tag" -f hardware_run_id="$$hr" >/dev/null; \
	log "release $(TAG) ready: $$("$$gh" release view "$$tag" --json url --jq '.url')"

release-notes:
	@test -n "$(TAG)" || { echo "error: set TAG=vX.Y.Z" >&2; exit 1; }
	@src="$(NOTES)"; \
	if [ -z "$$src" ]; then \
		test -f "$(CHANGELOG)" || { echo "error: $(CHANGELOG) not found; create it or pass NOTES=<markdown file>" >&2; exit 1; }; \
		src="$(BUILD_DIR)/release-notes-$(TAG).md"; mkdir -p "$(BUILD_DIR)"; \
		awk -v tag="$(TAG)" '\
			BEGIN { t = tag; sub(/^v/, "", t); on = 0 } \
			/^## / { \
				if (on) exit; \
				h = $$0; sub(/^## +/, "", h); sub(/^\[/, "", h); sub(/\].*$$/, "", h); sub(/^v/, "", h); \
				if (h == t) { on = 1; next } \
			} \
			on { print } \
		' "$(CHANGELOG)" > "$$src"; \
		if [ ! -s "$$src" ]; then rm -f "$$src"; echo "error: no '## [$(TAG)]' section (or matching version) in $(CHANGELOG)" >&2; exit 1; fi; \
	fi; \
	test -f "$$src" || { echo "error: notes file not found: $$src" >&2; exit 1; }; \
	$(GH) release edit "$(TAG)" --notes-file "$$src"
	@echo "release $(TAG) body updated from $(or $(NOTES),$(CHANGELOG) section)"

release-client:
	@test -n "$(TAG)" || { echo "error: set TAG=vX.Y.Z" >&2; exit 1; }
	$(GH) workflow run release-client.yml --ref $(BRANCH) -f tag="$(TAG)"
	@echo "release-client.yml dispatched for $(TAG); check: $(GH) run list --workflow=release-client.yml --limit 1"

release-hardware:
	@test -n "$(TAG)" || { echo "error: set TAG=vX.Y.Z" >&2; exit 1; }
	$(GH) workflow run build-hardware.yml --ref $(BRANCH) -f release_tag="$(TAG)"
	@echo "build-hardware.yml dispatched for $(TAG); check: $(GH) run list --workflow=build-hardware.yml --limit 1"

release-image:
	@test -n "$(TAG)" || { echo "error: set TAG=vX.Y.Z" >&2; exit 1; }
	@hr="$(HARDWARE_RUN)"; \
	if [ -z "$$hr" ]; then hr=$$($(GH) run list --workflow=build-hardware.yml --branch $(BRANCH) --status success --limit 1 --json databaseId --jq '.[0].databaseId'); fi; \
	if [ -z "$$hr" ]; then echo "error: no successful build-hardware.yml run on $(BRANCH); pass HARDWARE_RUN=<run id>" >&2; exit 1; fi; \
	echo "build-image.yml release_tag=$(TAG) hardware_run_id=$$hr"; \
	$(GH) workflow run build-image.yml --ref $(BRANCH) -f release_tag="$(TAG)" -f hardware_run_id="$$hr"
	@echo "build-image.yml dispatched for $(TAG); check: $(GH) run list --workflow=build-image.yml --limit 1"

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
