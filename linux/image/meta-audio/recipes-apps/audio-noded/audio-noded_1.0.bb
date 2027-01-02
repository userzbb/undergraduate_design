SUMMARY = "Zynq Audio Studio board daemon (prebuilt static Go binary)"
DESCRIPTION = "Installs the prebuilt audio-noded daemon, its systemd unit, config, static eth0 network and SSH authorized_keys."
LICENSE = "CLOSED"

# Text assets are unpacked into ${WORKDIR}; the prebuilt binary and KWS model
# are staged directly into this recipe's files/ directory by
# scripts/build-board.sh and are intentionally not listed in SRC_URI so a
# missing binary produces a clear task-time error below.
SRC_URI = " \
    file://audio-noded.service \
    file://config.json \
    file://10-eth0-static.network \
    file://authorized_keys \
"
S = "${WORKDIR}"

inherit systemd

# SSH login user/home and numeric ownership used for the installed
# authorized_keys. EDF images are assumed to create the amd-edf user with
# uid/gid 1000; override these in local.conf if the image assigns different IDs.
AUDIO_SSH_USER ?= "amd-edf"
AUDIO_SSH_UID ?= "1000"
AUDIO_SSH_GID ?= "1000"

# Staged by scripts/build-board.sh:
#   files/audio-noded       static linux/arm binary
#   files/models/kws/       optional KWS model files copied from repo models/kws
AUDIO_NODED_BIN ?= "${THISDIR}/files/audio-noded"
AUDIO_MODELS_DIR ?= "${THISDIR}/files/models/kws"

SYSTEMD_SERVICE:${PN} = "audio-noded.service"
SYSTEMD_AUTO_ENABLE:${PN} = "enable"

# The prebuilt Go binary is already static; do not strip or debug-split it.
INHIBIT_PACKAGE_STRIP = "1"
INHIBIT_PACKAGE_DEBUG_SPLIT = "1"
INSANE_SKIP:${PN} += "already-stripped"

CONFFILES:${PN} += " \
    ${sysconfdir}/audio-noded/config.json \
    ${sysconfdir}/systemd/network/10-eth0-static.network \
"

FILES:${PN} += " \
    ${systemd_system_unitdir}/audio-noded.service \
    ${sysconfdir}/audio-noded/config.json \
    ${sysconfdir}/systemd/network/10-eth0-static.network \
    /home/${AUDIO_SSH_USER}/.ssh/authorized_keys \
    ${datadir}/audio-noded/models/kws \
"

do_install() {
    if [ ! -f "${AUDIO_NODED_BIN}" ]; then
        bbfatal "Missing prebuilt binary ${AUDIO_NODED_BIN}. Run scripts/build-board.sh from the repository root before running bitbake."
    fi

    # Daemon binary (root:root, 0755).
    install -d -m 0755 ${D}${bindir}
    install -m 0755 "${AUDIO_NODED_BIN}" ${D}${bindir}/audio-noded

    # systemd service (root:root, 0644); enabled by systemd.bbclass.
    install -d -m 0755 ${D}${systemd_system_unitdir}
    install -m 0644 ${WORKDIR}/audio-noded.service ${D}${systemd_system_unitdir}/audio-noded.service

    # Runtime config (root:root, 0644).
    install -d -m 0755 ${D}${sysconfdir}/audio-noded
    install -m 0644 ${WORKDIR}/config.json ${D}${sysconfdir}/audio-noded/config.json

    # systemd-networkd static configuration for eth0 (root:root, 0644).
    install -d -m 0755 ${D}${sysconfdir}/systemd/network
    install -m 0644 ${WORKDIR}/10-eth0-static.network ${D}${sysconfdir}/systemd/network/10-eth0-static.network

    # Public-only SSH key for amd-edf: dir 0700, file 0600, owned by the
    # login user so OpenSSH StrictModes accepts the key.
    install -d -m 0755 -o ${AUDIO_SSH_UID} -g ${AUDIO_SSH_GID} ${D}/home/${AUDIO_SSH_USER}
    install -d -m 0700 -o ${AUDIO_SSH_UID} -g ${AUDIO_SSH_GID} ${D}/home/${AUDIO_SSH_USER}/.ssh
    install -m 0600 -o ${AUDIO_SSH_UID} -g ${AUDIO_SSH_GID} ${WORKDIR}/authorized_keys ${D}/home/${AUDIO_SSH_USER}/.ssh/authorized_keys

    # KWS model (optional; staged by scripts/build-board.sh from models/kws).
    install -d -m 0755 ${D}${datadir}/audio-noded/models/kws
    if [ -d "${AUDIO_MODELS_DIR}" ] && [ -f "${AUDIO_MODELS_DIR}/model.json" ]; then
        cp -R "${AUDIO_MODELS_DIR}/." ${D}${datadir}/audio-noded/models/kws/
        find ${D}${datadir}/audio-noded/models/kws -type f -exec chmod 0644 {} +
    else
        bbwarn "KWS model files not staged in ${AUDIO_MODELS_DIR}; the image will start without a model. Run scripts/build-board.sh after models/kws exists."
    fi
}
