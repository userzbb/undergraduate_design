SUMMARY = "AX7Z020 trigger capture and UDP session tool"
LICENSE = "CLOSED"
RDEPENDS:${PN} += "zcap-module"
FILESEXTRAPATHS:prepend := "${THISDIR}/../../../../app:${THISDIR}/../../../../driver:"
SRC_URI = "file://zcap.c;subdir=app file://zcap_window.c;subdir=app \
           file://zcap_window.h;subdir=app file://zcap_uapi.h;subdir=driver"
S = "${UNPACKDIR}/app"

do_compile() {
    ${CC} ${CPPFLAGS} ${CFLAGS} ${LDFLAGS} -std=c11 zcap.c zcap_window.c -o zcap
}

do_install() {
    install -d ${D}${bindir}
    install -m 0755 zcap ${D}${bindir}/zcap
}
