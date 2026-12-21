CC ?= cc
CFLAGS ?= -O2 -std=c11 -Wall -Wextra -Werror

zcap: zcap.c zcap_window.c zcap_window.h ../driver/zcap_uapi.h
	$(CC) $(CPPFLAGS) $(CFLAGS) $(LDFLAGS) zcap.c zcap_window.c $(LDLIBS) -o $@

.PHONY: clean
clean:
	rm -f zcap
