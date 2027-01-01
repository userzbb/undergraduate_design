SUMMARY = "AX7Z020 trigger capture and UDP session tool"
LICENSE = "CLOSED"
RDEPENDS:${PN} += "zcap-module"
FILESEXTRAPATHS:prepend := "${THISDIR}/../../../../app:${THISDIR}/../../../../driver:"
SRC_URI = "file://zcap.c;subdir=app file://zcap_window.c;subdir=app \
           file://zcap_window.h;subdir=app file://zcap_uapi.h;subdir=driver \
           file://10-eth0-static.network file://authorized_keys"
S = "${UNPACKDIR}/app"
FILES:${PN} += "${sysconfdir}/systemd/network/10-eth0-static.network /home/amd-edf/.ssh/authorized_keys"

do_compile() {
    ${CC} ${CPPFLAGS} ${CFLAGS} ${LDFLAGS} -std=c11 zcap.c zcap_window.c -o zcap
}

do_install() {
    install -d ${D}${bindir}
    install -m 0755 zcap ${D}${bindir}/zcap
    install -d ${D}${sysconfdir}/systemd/network
    install -m 0644 ${UNPACKDIR}/10-eth0-static.network ${D}${sysconfdir}/systemd/network/10-eth0-static.network
    install -d -m 0700 ${D}/home/amd-edf/.ssh
    install -m 0600 ${UNPACKDIR}/authorized_keys ${D}/home/amd-edf/.ssh/authorized_keys
}

pkg_postinst:${PN}() {
    chown -R 1000:1000 $D/home/amd-edf/.ssh
}
