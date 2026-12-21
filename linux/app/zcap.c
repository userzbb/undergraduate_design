#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <getopt.h>
#include <inttypes.h>
#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/random.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>

#include "../driver/zcap_uapi.h"
#include "zcap_window.h"

#define ENVELOPE_BYTES 16U
#define FRAMES_PER_READ 16U

struct options {
    struct zcap_start start;
    struct sockaddr_in dest;
    const char *out;
    size_t pre, post;
    uint64_t timeout_ms;
    int net;
};

struct report {
    uint64_t session, start_ns, end_ns, tx_frames;
    uint64_t cpu_start[2], cpu_end[2];
    struct zcap_status dev;
    const char *reason, *detail;
};

static volatile sig_atomic_t interrupted;

static void on_signal(int signum)
{
    (void)signum;
    interrupted = 1;
}

static uint64_t monotonic_ns(void)
{
    struct timespec now;

    clock_gettime(CLOCK_MONOTONIC, &now);
    return (uint64_t)now.tv_sec * 1000000000U + (uint64_t)now.tv_nsec;
}

static uint64_t decode_le(const unsigned char *bytes, size_t count)
{
    uint64_t result = 0;

    for (size_t i = 0; i < count; i++)
        result |= (uint64_t)bytes[i] << (8 * i);
    return result;
}

static void encode_le(unsigned char *bytes, uint64_t value, size_t count)
{
    for (size_t i = 0; i < count; i++)
        bytes[i] = (unsigned char)(value >> (8 * i));
}

static void cpu_ticks(uint64_t elapsed[2])
{
    unsigned long long values[8];
    FILE *fp = fopen("/proc/stat", "r");

    if (!fp)
        return;
    if (fscanf(fp, "cpu %llu %llu %llu %llu %llu %llu %llu %llu", &values[0], &values[1],
               &values[2], &values[3], &values[4], &values[5], &values[6], &values[7]) == 8) {
        for (size_t i = 0; i < 8; i++)
            elapsed[0] += values[i];
        elapsed[1] = values[3] + values[4];
    }
    fclose(fp);
}

static uint64_t number(const char *text, uint64_t max)
{
    char *end;
    uint64_t value;

    errno = 0;
    value = strtoull(text, &end, 10);
    if (*text < '0' || *text > '9' || end == text || *end || errno || value > max) {
        fprintf(stderr, "Invalid number: %s\n", text);
        exit(2);
    }
    return value;
}

static int parse_run(int argc, char **argv, struct options *opt)
{
    static const struct option flags[] = {
        {"mode", required_argument, NULL, 'm'}, {"samples", required_argument, NULL, 's'},
        {"duration", required_argument, NULL, 'd'}, {"pre", required_argument, NULL, 'p'},
        {"post", required_argument, NULL, 'q'}, {"threshold", required_argument, NULL, 't'},
        {"timeout-ms", required_argument, NULL, 'T'}, {"pulse-index", required_argument, NULL, 'i'},
        {"dest", required_argument, NULL, 'n'}, {"out", required_argument, NULL, 'o'}, {0},
    };
    int option;
    uint64_t sample_limit = 0;

    *opt = (struct options){
        .start = {.version = ZCAP_ABI_VERSION, .size = sizeof(opt->start), .pulse_index = 2048},
        .dest = {.sin_family = AF_INET}, .pre = 1024, .post = 1024, .timeout_ms = 2000, .net = -1,
    };
    while ((option = getopt_long(argc, argv, "", flags, NULL)) != -1) {
        switch (option) {
        case 'm':
            if (!strcmp(optarg, "pulse")) opt->start.mode = ZCAP_MODE_PULSE;
            else if (!strcmp(optarg, "ramp")) opt->start.mode = ZCAP_MODE_RAMP;
            else return -1;
            break;
        case 's':
            if (sample_limit) return -1;
            sample_limit = number(optarg, UINT64_MAX);
            if (!sample_limit || sample_limit % ZCAP_SAMPLES_PER_FRAME) return -1;
            break;
        case 'd': {
            uint64_t seconds;

            if (sample_limit) return -1;
            seconds = number(optarg, (UINT64_MAX - ZCAP_SAMPLES_PER_FRAME + 1) / ZCAP_RATE_HZ);
            if (!seconds) return -1;
            sample_limit = (seconds * ZCAP_RATE_HZ + ZCAP_SAMPLES_PER_FRAME - 1) /
                           ZCAP_SAMPLES_PER_FRAME * ZCAP_SAMPLES_PER_FRAME;
            break;
        }
        case 'p': opt->pre = number(optarg, ZCAP_WINDOW_MAX); break;
        case 'q': opt->post = number(optarg, ZCAP_WINDOW_MAX); break;
        case 'T':
            opt->timeout_ms = number(optarg, 60000);
            if (!opt->timeout_ms) return -1;
            break;
        case 't': {
            char *end;
            long threshold = strtol(optarg, &end, 10);

            if (end == optarg || *end || threshold < INT16_MIN || threshold > INT16_MAX) return -1;
            opt->start.threshold = (int32_t)threshold;
            break;
        }
        case 'i': opt->start.pulse_index = number(optarg, UINT64_MAX); break;
        case 'n': {
            const char *port = strchr(optarg, ':');
            char address[INET_ADDRSTRLEN];

            if (!port || port == optarg || (size_t)(port - optarg) >= sizeof(address)) return -1;
            memcpy(address, optarg, (size_t)(port - optarg));
            address[port - optarg] = '\0';
            opt->dest.sin_port = htons((uint16_t)number(port + 1, 65535));
            if (!opt->dest.sin_port || inet_pton(AF_INET, address, &opt->dest.sin_addr) != 1) return -1;
            break;
        }
        case 'o': opt->out = optarg; break;
        default: return -1;
        }
    }
    opt->start.frame_limit = sample_limit / ZCAP_SAMPLES_PER_FRAME;
    return opt->out && optind == argc ? 0 : -1;
}

static int control_socket(int server)
{
    static const char name[] = "ax7z020-zcap-v1";
    struct sockaddr_un address = {.sun_family = AF_UNIX};
    socklen_t bytes = offsetof(struct sockaddr_un, sun_path) + sizeof(name);
    int fd = socket(AF_UNIX, SOCK_SEQPACKET | SOCK_CLOEXEC | (server ? SOCK_NONBLOCK : 0), 0);

    if (fd < 0)
        return -1;
    memcpy(address.sun_path + 1, name, sizeof(name) - 1);
    if (server ? (bind(fd, (void *)&address, bytes) || listen(fd, 4))
               : connect(fd, (void *)&address, bytes)) {
        int saved = errno;
        close(fd);
        errno = saved;
        return -1;
    }
    return fd;
}

static int control_request(const char *command)
{
    char response[128];
    ssize_t count;
    struct timeval timeout = {.tv_sec = 2};
    int fd = control_socket(0);

    if (fd < 0)
        return -1;
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout));
    count = send(fd, command, strlen(command), MSG_NOSIGNAL);
    if (count > 0)
        count = recv(fd, response, sizeof(response) - 1, 0);
    close(fd);
    if (count <= 0)
        return -1;
    response[count] = '\0';
    puts(response);
    return strncmp(response, "error", 5) ? 0 : -1;
}

static void service_control(int listener, int device, struct report *report)
{
    char command[16] = {0}, reply[128];
    struct timeval timeout = {.tv_usec = 50000};
    struct zcap_status state;
    int fd = accept4(listener, NULL, NULL, SOCK_CLOEXEC);
    ssize_t count;

    if (fd < 0)
        return;
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout));
    count = recv(fd, command, sizeof(command) - 1, 0);
    if (count <= 0) {
        close(fd);
        return;
    }
    if (!strcmp(command, "status") && !ioctl(device, ZCAP_IOC_STATUS, &state))
        snprintf(reply, sizeof(reply), "session=%" PRIu64 " state=%u fault=%u dma_frames=%" PRIu64,
                 report->session, state.state, state.fault, (uint64_t)state.dma_frames);
    else if (!strcmp(command, "stop") && !ioctl(device, ZCAP_IOC_STOP))
        snprintf(reply, sizeof(reply), "stopping");
    else if (!strcmp(command, "cancel")) {
        interrupted = 1;
        snprintf(reply, sizeof(reply), "cancelling");
    } else
        snprintf(reply, sizeof(reply), "error: invalid or failed control request");
    send(fd, reply, strlen(reply), MSG_NOSIGNAL);
    close(fd);
}

static int inspect_frame(const unsigned char *frame, uint64_t sequence, struct zcap_window *window)
{
    uint64_t first = sequence * ZCAP_SAMPLES_PER_FRAME;

    if (memcmp(frame, "ZCAP\1\0\40\0", 8) || decode_le(frame + 8, 8) != sequence ||
        decode_le(frame + 16, 8) != first || decode_le(frame + 24, 4) != 0x40100U ||
        decode_le(frame + 28, 4))
        return -1;
    for (unsigned int i = 0; i < ZCAP_SAMPLES_PER_FRAME; i++) {
        int value = (int)decode_le(frame + 32 + 4 * i, 2);
        uint16_t flags = (uint16_t)decode_le(frame + 34 + 4 * i, 2);
        struct zcap_sample sample = {.value = value < 32768 ? value : value - 65536, .flags = flags};

        if (flags & ~1U)
            return -1;
        if (window && zcap_window_feed(window, first + i, sample) == ZCAP_GAP)
            return -1;
    }
    return 0;
}

static FILE *open_output(const char *dir, const char *name, char path[4096])
{
    if (snprintf(path, 4096, "%s/%s", dir, name) >= 4096) {
        errno = ENAMETOOLONG;
        return NULL;
    }
    return fopen(path, "wb");
}

static int publish(FILE *fp, const char path[4096])
{
    char finished[4096];
    size_t length = strlen(path);
    int err = fflush(fp) || fsync(fileno(fp));

    if (fclose(fp)) err = -1;
    memcpy(finished, path, length - 4);
    finished[length - 4] = '\0';
    return err || rename(path, finished) ? -1 : 0;
}

static int save_report(const struct options *opt, struct report *report, const struct zcap_window *window)
{
    char path[4096];
    FILE *fp;
    bool event = window && window->state == ZCAP_COMPLETE && !strcmp(report->reason, "complete");

    if (event) {
        fp = open_output(opt->out, "capture.bin.tmp", path);
        if (!fp) return -1;
        for (size_t i = 0; i < window->written; i++) {
            unsigned char raw[4];

            encode_le(raw, (uint16_t)window->record[i].value, 2);
            encode_le(raw + 2, window->record[i].flags, 2);
            if (fwrite(raw, 1, sizeof(raw), fp) != sizeof(raw)) {
                fclose(fp);
                return -1;
            }
        }
        if (publish(fp, path)) return -1;
    }
    fp = open_output(opt->out, "status.json.tmp", path);
    if (!fp) return -1;
    fprintf(fp, "{\n  \"schema\":\"zcap-status-v1\",\n  \"session_id\":\"%" PRIu64 "\",\n"
            "  \"mode\":\"%s\",\n  \"state\":\"terminal\",\n  \"reason\":\"%s\",\n  \"detail\":\"%s\",\n"
            "  \"sample_rate_hz\":%u,\n  \"start_ns\":\"%" PRIu64 "\",\n  \"end_ns\":\"%" PRIu64 "\",\n"
            "  \"source_samples\":\"%" PRIu64 "\",\n  \"source_frames\":\"%" PRIu64 "\",\n"
            "  \"dma_frames\":\"%" PRIu64 "\",\n  \"tx_submitted_frames\":\"%" PRIu64 "\",\n"
            "  \"capture_errors\":\"%u\",\n  \"tx_errors\":\"%u\",\n"
            "  \"cpu_start\":{\"total\":\"%" PRIu64 "\",\"idle\":\"%" PRIu64 "\"},\n"
            "  \"cpu_end\":{\"total\":\"%" PRIu64 "\",\"idle\":\"%" PRIu64 "\"}",
            report->session, opt->start.mode == ZCAP_MODE_PULSE ? "pulse" : "ramp",
            report->reason, report->detail, ZCAP_RATE_HZ, report->start_ns, report->end_ns,
            (uint64_t)report->dev.source_samples, (uint64_t)report->dev.source_frames,
            (uint64_t)report->dev.dma_frames, report->tx_frames,
            (unsigned int)(report->dev.fault || !strcmp(report->reason, "capture_error")),
            (unsigned int)!strcmp(report->reason, "tx_error"),
            report->cpu_start[0], report->cpu_start[1], report->cpu_end[0], report->cpu_end[1]);
    if (event)
        fprintf(fp, ",\n  \"event\":{\"first_sample\":\"%" PRIu64 "\",\"trigger_index\":\"%" PRIu64 "\","
                "\"pre\":%zu,\"post\":%zu,\"threshold\":%d}", window->trigger_index - window->pre,
                window->trigger_index, window->pre, window->post, opt->start.threshold);
    fputs("\n}\n", fp);
    if (ferror(fp)) {
        fclose(fp);
        return -1;
    }
    return publish(fp, path);
}

static int capture(struct options *opt, int device, int server)
{
    struct report report = {.reason = "complete", .detail = "none"};
    struct zcap_window history, *window = NULL;
    struct pollfd fds[] = {{.fd = device, .events = POLLIN}, {.fd = server, .events = POLLIN}};
    unsigned char data[FRAMES_PER_READ * ZCAP_FRAME_BYTES];
    unsigned char packet[ENVELOPE_BYTES + ZCAP_FRAME_BYTES] = "ZUDP\1\0\20\0";
    uint64_t sequence = 0, deadline;
    bool trigger_stopped = false;

    if (opt->start.mode == ZCAP_MODE_PULSE) {
        window = &history;
        if (zcap_window_init(window, opt->pre, opt->post)) return -1;
    }
    if (getrandom(&report.session, sizeof(report.session), 0) != sizeof(report.session) || !report.session)
        return -1;
    encode_le(packet + 8, report.session, 8);
    if (mkdir(opt->out, 0755)) return -1;
    cpu_ticks(report.cpu_start);
    report.start_ns = monotonic_ns();
    if (ioctl(device, ZCAP_IOC_START, &opt->start)) return -1;
    deadline = report.start_ns + opt->timeout_ms * 1000000U;
    while (!interrupted) {
        ssize_t count;
        int ready = poll(fds, 2, 20);

        if (ready < 0) {
            if (errno == EINTR) continue;
            report.detail = "poll";
            goto capture_error;
        }
        if (fds[1].revents & POLLIN) service_control(server, device, &report);
        if (interrupted) break;
        if (!fds[0].revents) {
            if (window && window->state == ZCAP_WAITING && monotonic_ns() >= deadline) {
                report.reason = "timeout";
                break;
            }
            continue;
        }
        count = read(device, data, sizeof(data));
        if (count < 0 && (errno == EAGAIN || errno == EINTR)) continue;
        if (count < 0 || count % ZCAP_FRAME_BYTES) {
            report.detail = "read";
            goto capture_error;
        }
        if (!count) {
            if (window && window->state != ZCAP_COMPLETE) {
                report.reason = "cancelled";
                report.detail = "ended_before_event";
            }
            break;
        }
        for (ssize_t offset = 0; offset < count; offset += ZCAP_FRAME_BYTES) {
            if (inspect_frame(data + offset, sequence++, window)) {
                report.detail = "gap_or_invalid_frame";
                goto capture_error;
            }
            if (opt->net >= 0) {
                memcpy(packet + ENVELOPE_BYTES, data + offset, ZCAP_FRAME_BYTES);
                if (sendto(opt->net, packet, sizeof(packet), 0, (void *)&opt->dest, sizeof(opt->dest)) != sizeof(packet)) {
                    report.reason = "tx_error";
                    report.detail = "udp_submit";
                    goto finish;
                }
                report.tx_frames++;
            }
        }
        if (window && (window->state == ZCAP_WAITING || window->state == ZCAP_COLLECTING ||
                       window->state == ZCAP_COMPLETE) &&
            (window->state == ZCAP_WAITING ?
             window->next_index >= opt->timeout_ms * (ZCAP_RATE_HZ / 1000U) :
             window->trigger_index >= opt->timeout_ms * (ZCAP_RATE_HZ / 1000U))) {
            report.reason = "timeout";
            break;
        }
        if (window && window->state == ZCAP_COMPLETE && !trigger_stopped) {
            if (ioctl(device, ZCAP_IOC_STOP)) {
                report.detail = "stop";
                goto capture_error;
            }
            trigger_stopped = true;
        }
    }
    if (interrupted) report.reason = "cancelled";
    goto finish;

capture_error:
    report.reason = "capture_error";
finish:
    report.end_ns = monotonic_ns();
    cpu_ticks(report.cpu_end);
    if (ioctl(device, ZCAP_IOC_ABORT) || ioctl(device, ZCAP_IOC_STATUS, &report.dev)) return -1;
    if (report.dev.fault && strcmp(report.reason, "tx_error")) {
        report.reason = "capture_error";
        report.detail = report.dev.fault == ZCAP_FAULT_OVERFLOW ? "overflow" :
                        report.dev.fault == ZCAP_FAULT_TIMEOUT ? "stop_timeout" : "dma";
    }
    if (save_report(opt, &report, window)) return -1;
    printf("session=%" PRIu64 " reason=%s\n", report.session, report.reason);
    return !strcmp(report.reason, "complete") ? 0 : 1;
}

int main(int argc, char **argv)
{
    struct options options;
    int device, server, rc;
    __u32 version;

    if (argc == 2 && (!strcmp(argv[1], "status") || !strcmp(argv[1], "stop") || !strcmp(argv[1], "cancel"))) {
        if (!control_request(argv[1])) return 0;
        perror("zcap control");
        return 1;
    }
    if (argc < 2 || strcmp(argv[1], "run") || parse_run(argc - 1, argv + 1, &options)) {
        fprintf(stderr, "Usage: zcap run --out DIR [--mode ramp|pulse] [--samples N|--duration S]\n"
                        "       [--dest IP:PORT] [--threshold LEVEL --pre N --post N --timeout-ms MS --pulse-index I]\n"
                        "       zcap status|stop|cancel\n");
        return 2;
    }
    signal(SIGINT, on_signal);
    signal(SIGTERM, on_signal);
    device = open("/dev/zcap0", O_RDONLY | O_NONBLOCK | O_CLOEXEC);
    if (device < 0 || ioctl(device, ZCAP_IOC_GET_ABI, &version) || version != ZCAP_ABI_VERSION) {
        fprintf(stderr, "Cannot open /dev/zcap0 or unsupported capture ABI\n");
        return 1;
    }
    server = control_socket(1);
    if (server < 0) {
        perror("zcap control socket");
        return 1;
    }
    if (options.dest.sin_port) {
        options.net = socket(AF_INET, SOCK_DGRAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
        if (options.net < 0) {
            perror("zcap UDP socket");
            return 1;
        }
    }
    rc = capture(&options, device, server);
    if (rc < 0) perror("zcap capture");
    close(device);
    close(server);
    if (options.net >= 0) close(options.net);
    return rc < 0 ? 1 : rc;
}
