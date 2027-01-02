#!/usr/bin/env python3
"""Static contract checks for the HLS-route HW DSP accelerator.

Checks (read-only) the thin SystemVerilog wrapper against the normative
contract in specs/001-audio-studio/contracts/hw-dsp.md and the driver
assumptions in internal/hwdsp:

  * audio_dsp_top port list and Vivado interface attributes
  * AXI4-Lite register map words / ID / VERSION / reset values
  * AXI4-Stream 32-bit packing and tlast-on-hop-boundary logic
  * CAPABILITIES[0]=0 (no ASR tap), no extra PL pins
  * golden vector config sanity / doc errata

Usage:
  python scripts/hw-dsp-verify/check_contract.py \
      --sv ../hardware/rtl/hw_dsp/audio_dsp_top.sv \
      [--json out.json]
"""
from __future__ import annotations

import argparse
import glob
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vec_tool import parse_vec  # noqa: E402

REQUIRED_PORTS = [
    "s_axi_aclk", "s_axi_aresetn",
    "s_axi_awaddr", "s_axi_awprot", "s_axi_awvalid", "s_axi_awready",
    "s_axi_wdata", "s_axi_wstrb", "s_axi_wvalid", "s_axi_wready",
    "s_axi_bresp", "s_axi_bvalid", "s_axi_bready",
    "s_axi_araddr", "s_axi_arprot", "s_axi_arvalid", "s_axi_arready",
    "s_axi_rdata", "s_axi_rresp", "s_axi_rvalid", "s_axi_rready",
    "s_axis_tdata", "s_axis_tvalid", "s_axis_tready", "s_axis_tlast",
    "m_axis_tdata", "m_axis_tvalid", "m_axis_tready", "m_axis_tlast",
]

EXPECTED_WORDS = {
    "W_ID": 0x0000, "W_VERSION": 0x0001, "W_CTRL": 0x0002, "W_STATUS": 0x0003,
    "W_STRENGTH": 0x0004, "W_BLOCK": 0x0005, "W_PROGRESS": 0x0006,
    "W_SPECTRUMSEQ": 0x0007, "W_COEF0": 0x0008, "W_COEF_LAST": 0x0025,
    "W_CAPS": 0x0026, "W_RESERVED": 0x0027, "W_SPEC_FIRST": 0x0C00,
    "W_SPEC_LAST": 0x0DFF,
}

# internal/hwdsp/regs.go byte offsets that the Go driver assumes.
DRIVER_REGS = {
    "RegID": 0x0000, "RegVersion": 0x0004, "RegCtrl": 0x0008,
    "RegStatus": 0x000C, "RegDenoiseStrength": 0x0010,
    "RegBlockFrames": 0x0014, "RegNoiseLearnProgress": 0x0018,
    "RegSpectrumSeq": 0x001C, "RegBiquadCoef": 0x0020,
    "RegCapabilities": 0x0098, "RegDMAStatus": 0x009C, "RegSpectrum": 0x3000,
}


class Results:
    def __init__(self) -> None:
        self.rows: list[dict] = []

    def add(self, name: str, ok: bool, detail: str, severity: str = "error") -> None:
        self.rows.append({"check": name, "ok": bool(ok), "severity": severity if not ok else "info", "detail": detail})

    def check(self, name: str, cond: bool, ok_detail: str, bad_detail: str, severity: str = "error") -> bool:
        self.add(name, cond, ok_detail if cond else bad_detail, severity)
        return cond

    def summary(self) -> tuple[int, int]:
        errs = sum(1 for r in self.rows if not r["ok"] and r["severity"] == "error")
        warns = sum(1 for r in self.rows if not r["ok"] and r["severity"] == "warning")
        return errs, warns


def parse_sv(path: str) -> dict:
    text = open(path, encoding="utf-8").read()
    m = re.search(r"\bmodule\s+(\w+)\s*\((.*?)\);", text, re.S)
    ports: list[dict] = []
    attrs: list[str] = []
    if m:
        body = m.group(2)
        for raw in body.splitlines():
            line = raw.strip()
            if line.startswith("(*"):
                attrs.append(line)
                continue
            pm = re.match(r"(input|output|inout)\s+(?:logic|wire|reg)?\s*(\[[^\]]+\])?\s*(\w+)", line)
            if pm:
                ports.append({"dir": pm.group(1), "width": (pm.group(2) or "").strip(), "name": pm.group(3)})
    params = dict(re.findall(r"localparam\s+(?:logic\s*)?(?:\[[^\]]+\]\s*)?(\w+)\s*=\s*([^;]+);", text))
    return {"text": text, "module": m.group(1) if m else None, "ports": ports, "attrs": attrs, "params": params}


def check_sv(sv_path: str, res: Results) -> dict:
    sv = parse_sv(sv_path)
    res.check("wrapper.module_name", sv["module"] == "audio_dsp_top",
              "module audio_dsp_top", f"unexpected module {sv['module']}")
    port_names = {p["name"]: p for p in sv["ports"]}
    missing = [p for p in REQUIRED_PORTS if p not in port_names]
    res.check("wrapper.ports", not missing, f"{len(REQUIRED_PORTS)} contract ports present",
              f"missing ports: {missing}")
    extra = [p for p in port_names if p not in REQUIRED_PORTS]
    res.add("wrapper.extra_ports", True, f"extra ports: {extra}" if extra else "none")

    # Direction checks for critical streams.
    for name, direction in (("s_axis_tready", "output"), ("m_axis_tvalid", "output"),
                            ("m_axis_tlast", "output"), ("m_axis_tdata", "output"),
                            ("s_axis_tdata", "input"), ("s_axis_tvalid", "input"),
                            ("m_axis_tready", "input")):
        p = port_names.get(name)
        res.check(f"wrapper.dir.{name}", p is not None and p["dir"] == direction,
                  f"{name} is {direction}", f"{name} direction is {p['dir'] if p else 'missing'}, expected {direction}")

    p = port_names.get("s_axis_tdata")
    res.check("wrapper.axis.width", p is not None and p["width"] == "[31:0]",
              "s_axis_tdata [31:0]", f"s_axis_tdata width {p['width'] if p else None}")
    p = port_names.get("m_axis_tdata")
    res.check("wrapper.axis.width_m", p is not None and p["width"] == "[31:0]",
              "m_axis_tdata [31:0]", f"m_axis_tdata width {p['width'] if p else None}")

    attrs_all = " ".join(sv["attrs"])
    for needle, label in (
        ("ASSOCIATED_BUSIF s_axi:s_axis:m_axis", "clock ASSOCIATED_BUSIF"),
        ("ASSOCIATED_RESET s_axi_aresetn", "clock ASSOCIATED_RESET"),
        ("POLARITY ACTIVE_LOW", "active-low reset polarity"),
        ("PROTOCOL AXI4LITE", "s_axi AXI4LITE"),
        ("DATA_WIDTH 32", "32-bit AXI-Lite"),
        ("TDATA_NUM_BYTES 4", "AXIS 4-byte TDATA"),
        ("HAS_TLAST 1", "AXIS HAS_TLAST"),
        ("HAS_TREADY 1", "AXIS HAS_TREADY"),
        ("FREQ_HZ 100000000", "100 MHz clock hint"),
    ):
        res.check(f"wrapper.attr.{label}", needle in attrs_all, f"present: {needle}",
                  f"missing interface attribute: {needle}")

    res.check("wrapper.id_literal", "32'h48574453" in sv["text"], "DSP_ID 0x48574453", "ID literal missing")
    res.check("wrapper.version_literal", "32'h00010000" in sv["text"], "DSP_VERSION 0x00010000", "VERSION literal missing")
    res.check("wrapper.coef_one", re.search(r"COEF_ONE\s*=\s*28'h0*800000", sv["text"]) is not None,
              "COEF_ONE = 28'h0800000 (Q5.23 1.0)", "COEF_ONE is not Q5.23 1.0 (28'h0800000)")
    res.check("wrapper.capabilities_zero", "W_CAPS:        reg_rdata_comb = 32'h0000_0000" in sv["text"] or
              re.search(r"W_CAPS:\s*reg_rdata_comb\s*=\s*32'h0+\s*;", sv["text"]) is not None,
              "CAPABILITIES reads 0 (no ASR tap)", "CAPABILITIES not tied to 0")
    res.check("wrapper.no_asr_port", "m_axis_asr" not in port_names,
              "no m_axis_asr (consistent with CAPABILITIES[0]=0)",
              "m_axis_asr present despite CAPABILITIES check", severity="warning")
    res.check("wrapper.tlast_hop", re.search(r"out_beat_cnt\s*==\s*7'd127", sv["text"]) is not None,
              "m_axis_tlast at beat 127 of 128-frame hop", "tlast hop counter pattern not found")
    res.check("wrapper.tready_gate", re.search(r"s_axis_tready\s*=\s*s_axi_aresetn\s*&&\s*ctrl_enable", sv["text"]) is not None,
              "s_axis_tready gated by reset and CTRL.enable",
              "s_axis_tready gating pattern not found; verify enable=0 stalls input")
    res.check("wrapper.spec_range", re.search(r"W_SPEC_FIRST\s*=\s*14'h0C00", sv["text"]) is not None and
              re.search(r"W_SPEC_LAST\s*=\s*14'h0DFF", sv["text"]) is not None,
              "SPECTRUM window words 0x0C00..0x0DFF (0x3000..0x37FC)",
              "SPECTRUM window word range mismatch")

    words: dict[str, int] = {}
    for name, expected in EXPECTED_WORDS.items():
        m = re.search(rf"{name}\s*=\s*14'h([0-9A-Fa-f]+)", sv["text"])
        got = int(m.group(1), 16) if m else None
        words[name] = got
        res.check(f"wrapper.word.{name}", got == expected,
                  f"{name}=0x{got:04x} as expected" if got is not None else "",
                  f"{name}=0x{got:04x} expected 0x{expected:04x}" if got is not None else f"{name} missing")
    return {"words": words, "port_count": len(sv["ports"]), "module": sv["module"]}


def parse_core_header(path: str) -> list[str]:
    text = open(path, encoding="utf-8").read()
    text = re.sub(r"//.*", "", text)
    m = re.search(r"void\s+audio_dsp_core\s*\((.*?)\)\s*;", text, re.S)
    if not m:
        return []
    params = []
    for raw in m.group(1).split(","):
        p = raw.strip()
        if not p:
            continue
        # Last identifier in the parameter declaration (handles `&name`).
        names = re.findall(r"[A-Za-z_]\w*", p)
        if names:
            params.append(names[-1])
    return params


def check_core_interface(sv_path: str, core_header: str, res: Results) -> None:
    if not os.path.exists(core_header):
        res.add("core.header_exists", False, f"missing {core_header}")
        return
    params = parse_core_header(core_header)
    res.check("core.header_params", len(params) == 19 and params[0] == "s_axis",
              f"parsed {len(params)} audio_dsp_core parameters",
              f"unexpected audio_dsp_core parameter list: {params}")
    sv = open(sv_path, encoding="utf-8").read()
    m = re.search(r"\baudio_dsp_core\s+u_core\s*\((.*?)\)\s*;", sv, re.S)
    if not m:
        res.add("wrapper.core_instance", False, "u_core audio_dsp_core instantiation not found")
        return
    conns = set(re.findall(r"\.(\w+)\s*\(", m.group(1)))
    res.add("wrapper.core_instance", True, f"u_core connected ports: {len(conns)}")
    stream_prefixes = {"s_axis": "s_axis", "m_axis": "m_axis", "m_spec": "m_spec"}
    for p in params:
        if p in stream_prefixes:
            pref = stream_prefixes[p]
            for suffix in ("TDATA", "TVALID", "TREADY"):
                port = f"{pref}_{suffix}"
                res.check(f"wrapper.conn.{port}", port in conns,
                          f"u_core.{port} connected",
                          f"u_core connection missing for core stream port {port}")
        else:
            res.check(f"wrapper.conn.{p}", p in conns,
                      f"u_core.{p} connected",
                      f"u_core connection missing for core port {p}")
    for port in ("ap_clk", "ap_rst_n", "ap_start", "ap_done", "ap_idle", "ap_ready"):
        res.check(f"wrapper.conn.{port}", port in conns,
                  f"u_core.{port} connected", f"u_core connection missing for {port}")
    res.check("wrapper.core_fsm", "core_ap_start" in sv and "CS_LAUNCH" in sv,
              "wrapper implements ap_ctrl_hs launch FSM (CS_IDLE/CS_LAUNCH/CS_RUN)",
              "wrapper does not launch the ap_ctrl_hs core")
    # Soft-reset drain of the spectrum snapshot stream: during discard the core
    # must not stall on m_spec (otherwise a snapshot hop deadlocks the reset).
    spec_drain = re.search(r"core_spec_tready\s*=\s*discard\s*\?\s*1'b1", sv) is not None
    res.check("wrapper.soft_reset_spec_drain", spec_drain,
              "m_spec stream drained during soft-reset discard",
              "core_spec_tready is not forced ready during discard: an in-flight hop that emits a "
              "512-beat m_spec snapshot (CTRL[3]=1 at a 2400-frame boundary) stalls the core and soft "
              "reset never completes", severity="error")
    # Input hop buffer: launches a core hop only when a full 128-frame hop is
    # buffered, and gates s_axis_tready on FIFO full.
    res.check("wrapper.input_hop_buffer",
              "in_mem [0:127]" in sv and "fifo_full" in sv and "in_push" in sv and "in_pop" in sv,
              "128-frame input hop buffer with full/empty handshake present",
              "input hop buffer missing or malformed", severity="error")
    res.check("wrapper.hop_launch_on_full",
              re.search(r"else if \(ctrl_enable && fifo_full\)", sv) is not None or
              re.search(r"else if \(fifo_full\)", sv) is not None,
              "core hop call launched only when a full hop is buffered",
              "hop launch condition does not gate on fifo_full", severity="warning")
    res.check("wrapper.hop_beat_cap",
              "hop_beat_cnt" in sv and "hop_in_fill" in sv,
              "per-call s_axis beat counter caps each hop at 128 beats",
              "per-call hop beat cap (hop_beat_cnt) missing", severity="warning")
    # Coherent spectrum read scan: publish swap deferred while a 512-word
    # scan is open; sequence/bank swap is atomic.
    res.check("wrapper.spectrum_coherent_scan",
              all(tok in sv for tok in ("scan_active", "scan_bank", "swap_pending", "scan_end", "publish_pending")),
              "double-buffer publication deferred across a 512-word read scan",
              "spectrum coherent-scan logic (scan_active/scan_bank/swap_pending) missing",
              severity="error")
    res.check("wrapper.write_through_learning",
              "view_noise_learning = !soft_reset_req && ctrl_learn_reg" in sv and
              "learn_start_pending" in sv,
              "CTRL[5]/STATUS[2] write-through and immediate progress=0 on new learning present",
              "write-through CTRL[5] / learn_start_pending status view missing", severity="warning")
    res.check("wrapper.ctrl_wr_autoclear_guard",
              re.search(r"ctrl_learn_reg && learn_arm && !soft_reset_evt && !ctrl_wr", sv) is not None,
              "learning auto-clear gated off on a same-cycle CTRL write",
              "auto-clear not gated against same-cycle CTRL write", severity="warning")
    # The HLS core's AXIS input register-slice asserts s_axis_TREADY even while
    # idle (ap_ctrl_hs not running). Wrapper must only present TVALID while a
    # hop call is actually in CS_RUN, otherwise the core latches the FIFO head
    # word while in_pop is gated, duplicating it into the hop's input stream.
    m_axis_valid = re.search(r"core_s_axis_tvalid\s*=\s*([^;]+);", sv, re.S)
    expr = " ".join(m_axis_valid.group(1).split()) if m_axis_valid else ""
    axis_gated = ("core_state == CS_RUN" in expr and "launch_hop" in expr)
    res.check("wrapper.core_axis_valid_gated", axis_gated,
              "core_s_axis_TVALID gated to an active CS_RUN hop call (both normal and discard)",
              "core_s_axis_TVALID expression lacks core_state==CS_RUN && launch_hop gating: the HLS "
              "core AXIS regslice asserts s_axis_TREADY even while idle (ap_ctrl_hs not running), so "
              "wrapper presents the FIFO head (or discard zeros when idle) while in_pop is gated, "
              "duplicating/polluting the next hop input (observed in RTL XSim integration)", severity="error")


def check_driver(repo_root: str, res: Results) -> None:
    path = os.path.join(repo_root, "internal", "hwdsp", "regs.go")
    if not os.path.exists(path):
        res.add("driver.regs", False, f"missing {path}")
        return
    text = open(path, encoding="utf-8").read()
    for name, expected in DRIVER_REGS.items():
        m = re.search(rf"{name}\s+uint32\s*=\s*(0x[0-9A-Fa-f]+)", text)
        got = int(m.group(1), 16) if m else None
        res.check(f"driver.{name}", got == expected,
                  f"{name}=0x{got:04x}" if got is not None else "",
                  f"{name}=0x{got:04x} expected 0x{expected:04x}" if got is not None else f"{name} missing")
    for literal, label in (("0x48574453", "ID"), ("0x00010000", "VERSION")):
        res.check(f"driver.{label}", literal in text, f"Expected{label} {literal} present",
                  f"Expected{label} {literal} missing")
    # Reserved 0x009C is declared in the driver as RegDMAStatus (legacy draft
    # name) but the contract removed it; only an error if the driver uses it.
    uses = re.findall(r"RegDMAStatus", text)
    bus_text = ""
    for fn in ("bus.go", "device_test.go"):
        p = os.path.join(repo_root, "internal", "hwdsp", fn)
        if os.path.exists(p):
            bus_text += open(p, encoding="utf-8").read()
    res.check("driver.reserved_009c_unused", "RegDMAStatus" not in bus_text,
              "RegDMAStatus (0x009C reserved) never accessed by driver",
              "driver accesses RegDMAStatus at 0x009C which contract marks reserved",
              severity="warning")
    res.check("driver.output_formula", "if hops < 4" in text and "return (hops - 3) * Hop" in text,
              "OutputFramesAvailable matches 128*max(0,floor(N/128)-3)",
              "OutputFramesAvailable formula differs from contract")


def check_vectors(repo_root: str, res: Results) -> None:
    paths = sorted(glob.glob(os.path.join(repo_root, "hardware/sim/hwdsp/vectors/*.vec")))
    res.check("vectors.files", len(paths) == 8, f"{len(paths)} vectors present", f"expected 8 vectors, got {len(paths)}")
    for p in paths:
        v = parse_vec(p)
        supported = v.ctrl & ~0x3F
        res.check(f"vector.{v.name}.ctrl_bits", supported == 0,
                  f"ctrl=0x{v.ctrl:02x} uses only contracted CTRL[5:0]",
                  f"ctrl=0x{v.ctrl:02x} has unsupported/reserved bits 0x{supported:x}")
        res.check(f"vector.{v.name}.caps_bit6", (v.ctrl & 0x40) == 0,
                  "CTRL[6] (ASR tap) not requested",
                  "vector requests CTRL[6] although CAPABILITIES[0]=0", severity="warning")
        ident = all(
            (c & 0x0FFFFFFF) == (0x00800000 if i % 5 == 0 else 0)
            for i, c in enumerate(v.coefs)
        )
        if v.ctrl & 0x10:
            # Biquad enabled: words must be signed 28-bit Q5.23 payloads
            # sign-extended into 32 bits (upper 4 bits all equal bit 27).
            bad_coefs = []
            for c in v.coefs:
                payload = c & 0x0FFFFFFF
                sign_ext = payload | (0xF0000000 if payload & 0x08000000 else 0)
                if sign_ext != c:
                    bad_coefs.append(f"0x{c:08x}")
            res.check(f"vector.{v.name}.coef_format", not bad_coefs,
                      "30 coefs are sign-extended 28-bit Q5.23 payloads",
                      f"coefs not sign-extended 28-bit Q5.23: {bad_coefs[:5]}")
            res.add(f"vector.{v.name}.identity_coefs", True,
                    "biquad enabled; active coefs non-identity by design")
        else:
            res.check(f"vector.{v.name}.identity_coefs", ident,
                      "reset coefficients are Q5.23 identity (b0=0x00800000)",
                      "reset coefficients are not Q5.23 identity")
        if v.chunks:
            res.check(f"vector.{v.name}.chunks", sum(v.chunks) == len(v.input),
                      f"chunks sum {sum(v.chunks)} == input frames {len(v.input)}",
                      f"chunks sum {sum(v.chunks)} != input frames {len(v.input)}")


def check_docs(repo_root: str, res: Results) -> None:
    contract = os.path.join(repo_root, "specs/001-audio-studio/contracts/hw-dsp.md")
    if os.path.exists(contract):
        text = open(contract, encoding="utf-8").read()
        bad = "b0=0x00080000" in text
        res.add("docs.contract_identity_erratum", not bad,
                "contract BIQUAD_COEF reset line says b0=0x00080000 (1<<19), but Q5.23 1.0 is 0x00800000 (1<<23); "
                "golden vectors and tools/hwdspmodel use 0x00800000" if bad else
                "contract BIQUAD_COEF reset value matches Q5.23 1.0",
                severity="warning")
        res.add("docs.contract_erratum_note", True,
                "note: docs/hw-dsp.md and vectors use identity b0=0x00800000; wrapper uses 28'h0800000")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--sv", default="../hardware/rtl/hw_dsp/audio_dsp_top.sv")
    ap.add_argument("--core-header", default="../hw-dsp-hls/hardware/hls/audio_dsp_core.h")
    ap.add_argument("--repo-root", default=".")
    ap.add_argument("--json", default="")
    args = ap.parse_args()
    res = Results()
    if os.path.exists(args.sv):
        info = check_sv(args.sv, res)
        print(f"# checked wrapper: {args.sv} (module={info.get('module')}, ports={info['port_count']})")
        check_core_interface(args.sv, args.core_header, res)
    else:
        res.add("wrapper.exists", False, f"wrapper not found: {args.sv}")
    check_driver(args.repo_root, res)
    check_vectors(args.repo_root, res)
    check_docs(args.repo_root, res)

    errs, warns = res.summary()
    for r in res.rows:
        if r["ok"]:
            print(f"PASS  {r['check']}: {r['detail']}")
        else:
            tag = "FAIL" if r["severity"] == "error" else "WARN"
            print(f"{tag}  {r['check']}: {r['detail']}")
    print(f"\n# summary: {len(res.rows)} checks, {errs} errors, {warns} warnings")
    if args.json:
        os.makedirs(os.path.dirname(args.json), exist_ok=True)
        with open(args.json, "w", encoding="utf-8") as f:
            json.dump(res.rows, f, indent=2)
    return 1 if errs else 0


if __name__ == "__main__":
    raise SystemExit(main())
