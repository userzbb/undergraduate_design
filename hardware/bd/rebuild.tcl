# Rebuild the AX7Z020 audio-pl hardware:
#   PS7 + audio_ctrl (AXI4-Lite LED controller)
#       + audio_dsp_top (HLS DSP core wrapper, AXI4-Lite + AXI4-Stream)
#       + AXI DMA (simple mode, 32-bit, no SG)
#       + PS7 S_AXI_HP0 data path
# with Vivado 2026.2 in batch mode.
#
# Usage (from the repository root):
#   vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
#
# Prerequisite: the Vitis HLS DSP core IP exported under
#   build/hls/audio_dsp_core/hls/impl/ip (or the HLS import Tcl under
#   hardware/rtl/hw_dsp/ imports it). See docs/hw-dsp-bd.md.
#
# Outputs (all under build/vivado, repo-relative):
#   audio_routed.xsa  - fixed XSA including the bitstream
#   audio.xsa         - fixed XSA without the bitstream (SDT handoff)
#   audio_timing.rpt  - post-implementation timing summary
#   audio_utilization.rpt - post-implementation utilization report
#
# Gates: Vivado version 2026.2, clean BD validation, synthesis/implementation/
# bitstream complete, WNS >= 0 and no unconstrained internal endpoints.
# All paths are resolved relative to this script; no machine-specific paths.

set bd_dir [file dirname [file normalize [info script]]]
set repo [file normalize [file join $bd_dir ../..]]
set output [file join $repo build vivado]
set hw_dsp_dir [file join $repo hardware rtl hw_dsp]
set hls_work [file join $repo build hls audio_dsp_core]

foreach arg $argv {
    switch -- $arg {
        --bitstream {
            # Full flow (synth, impl, bitstream) is always run; flag accepted for CI.
        }
        default {
            error "Usage: vivado -mode batch -source hardware/bd/rebuild.tcl [-tclargs --bitstream]"
        }
    }
}

if {[version -short] ne "2026.2"} {
    error "This design requires Vivado 2026.2 (found [version -short])."
}
if {[get_projects -quiet] ne ""} {
    error "Run rebuild.tcl in a fresh Vivado session (no open project)."
}

file delete -force $output
file mkdir $output
set_param board.repoPaths [linsert [get_param board.repoPaths] 0 [file join $bd_dir boards]]

create_project audio $output -part xc7z020clg400-2
set_property BOARD_PART undergraduate.local:ax7z020_non_b:part0:1.0 [current_project]

# ---------------------------------------------------------------------------
# HLS DSP integration (owned by hw-dsp-hls-ip)
#   1. Source the HLS IP/RTL helper Tcl shipped under hardware/rtl/hw_dsp/*.tcl
#      before loading the block design.
#   2. Call audio_dsp_add_sources (audio_dsp_ip.tcl) to add the thin wrapper
#      audio_dsp_top.sv and the exported HLS core RTL (.v/.vh); fall back to
#      adding the same files directly if the helper proc is absent.
#   3. Add the exported .dat ROM-initialization files and include dir.
#      AUDIO_DSP_HLS_DIR overrides the work dir (matching audio_dsp_ip.tcl).
# ---------------------------------------------------------------------------
if {![file isdirectory $hw_dsp_dir]} {
    error "Missing HLS DSP directory: $hw_dsp_dir"
}
foreach hls_tcl [lsort [glob -nocomplain [file join $hw_dsp_dir *.tcl]]] {
    puts "AUDIO_HLS_TCL: $hls_tcl"
    source $hls_tcl
}

if {[info exists ::env(AUDIO_DSP_HLS_DIR)] && $::env(AUDIO_DSP_HLS_DIR) ne ""} {
    set hls_work [file normalize $::env(AUDIO_DSP_HLS_DIR)]
}

set dsp_wrapper [file join $hw_dsp_dir audio_dsp_top.sv]
if {![file exists $dsp_wrapper]} {
    error "Missing HLS wrapper: $dsp_wrapper"
}

if {[llength [info procs audio_dsp_add_sources]] > 0} {
    set dsp_added [audio_dsp_add_sources]
    puts "AUDIO_HLS_SOURCES: [llength $dsp_added] file(s) via audio_dsp_add_sources"
    set hls_verilog_dir [file join [audio_dsp_ip_dir] hdl verilog]
} else {
    add_files -norecurse [list $dsp_wrapper]
    set hls_ip_dir [file join $hls_work hls impl ip]
    if {![file exists [file join $hls_ip_dir component.xml]]} {
        error "HLS export IP not found at $hls_ip_dir (run hardware/rtl/hw_dsp/build_hls.ps1 -Flow csynth first)"
    }
    set hls_verilog_dir [file join $hls_ip_dir hdl verilog]
    set hls_verilog [lsort [concat \
        [glob -nocomplain [file join $hls_verilog_dir *.v]] \
        [glob -nocomplain [file join $hls_verilog_dir *.vh]]]]
    if {[llength $hls_verilog] == 0} {
        error "No HLS core Verilog sources in $hls_verilog_dir"
    }
    add_files -norecurse $hls_verilog
    puts "AUDIO_HLS_RTL: added wrapper + [llength $hls_verilog] HLS Verilog/header file(s) from $hls_verilog_dir"
}

# $readmemh ROM initialization files (audio_dsp_add_sources covers .v/.vh only).
set hls_data [lsort [glob -nocomplain [file join $hls_verilog_dir *.dat]]]
if {[llength $hls_data] > 0} {
    add_files -norecurse $hls_data
    foreach dat $hls_data {
        file copy -force $dat [file join $output [file tail $dat]]
    }
}
puts "AUDIO_HLS_DATA: [llength $hls_data] .dat file(s) from $hls_verilog_dir"

# HLS-generated Verilog includes .vh headers from its own directory.
set incdirs [get_property include_dirs [current_fileset]]
if {[lsearch -exact $incdirs $hls_verilog_dir] < 0} {
    set_property include_dirs [linsert $incdirs 0 $hls_verilog_dir] [current_fileset]
}

# RTL and constraints
add_files -norecurse [list [file join $repo hardware rtl audio_ctrl audio_ctrl_top.sv]]
add_files -fileset constrs_1 -norecurse [list [file join $repo hardware constraints audio_ctrl.xdc]]

# Block design (PS7 + control interconnect + audio_ctrl + audio_dsp + AXI DMA
# + SmartConnect to S_AXI_HP0)
source [file join $bd_dir audio_bd.tcl]
set design [get_files audio_bd.bd]
if {[llength $design] != 1} {
    error "audio_bd.bd was not created."
}

generate_target all $design
set wrapper [make_wrapper -files $design -top]
add_files -norecurse $wrapper
set_property top audio_bd_wrapper [current_fileset]
update_compile_order -fileset sources_1
puts "AUDIO_PROJECT: [file join $output audio.xpr]"

# Synthesis
launch_runs synth_1 -jobs 8
wait_on_run synth_1
set synth_status [get_property STATUS [get_runs synth_1]]
if {$synth_status ne "synth_design Complete!"} {
    error "Synthesis failed: $synth_status"
}
puts "AUDIO_SYNTH: $synth_status"

# Implementation + bitstream
launch_runs impl_1 -to_step write_bitstream -jobs 8
wait_on_run impl_1
set impl_status [get_property STATUS [get_runs impl_1]]
if {$impl_status ne "write_bitstream Complete!"} {
    error "Implementation/bitstream failed: $impl_status"
}
puts "AUDIO_IMPL: $impl_status"

open_run impl_1

# Reports
set timing_rpt [file join $output audio_timing.rpt]
set util_rpt [file join $output audio_utilization.rpt]
set methodology_rpt [file join $output audio_methodology.rpt]
report_timing_summary -delay_type min_max -report_unconstrained -max_paths 10 -file $timing_rpt
report_utilization -file $util_rpt
report_methodology -file $methodology_rpt

# Timing gate: WNS >= 0 (setup); WHS is reported for visibility
set setup_paths [get_timing_paths -delay_type max -max_paths 1]
if {[llength $setup_paths] == 0} {
    puts "AUDIO_TIMING_WARNING: no setup timing paths reported."
} else {
    set wns [get_property SLACK $setup_paths]
    puts "AUDIO_WNS: $wns ns"
    if {$wns < 0.0} {
        error "Timing gate failed: WNS = $wns ns (< 0)."
    }
}
set hold_paths [get_timing_paths -delay_type min -max_paths 1]
if {[llength $hold_paths] == 0} {
    puts "AUDIO_TIMING_WARNING: no hold timing paths reported."
} else {
    set whs [get_property SLACK $hold_paths]
    puts "AUDIO_WHS: $whs ns"
}

# Unconstrained-endpoint gate: report_timing_summary embeds the check_timing
# summary (e.g. "4. checking unconstrained_internal_endpoints (0)").
# LED output paths show under no_output_delay (static outputs); the gate is
# specifically zero unconstrained internal endpoints.
set rpt_fh [open $timing_rpt r]
set timing_text [read $rpt_fh]
close $rpt_fh
if {[regexp {unconstrained_internal_endpoints\s*\(([0-9]+)\)} $timing_text -> unconstrained]} {
    puts "AUDIO_UNCONSTRAINED_INTERNAL_ENDPOINTS: $unconstrained"
    if {$unconstrained > 0} {
        error "Timing gate failed: $unconstrained unconstrained internal endpoints."
    }
} else {
    error "Timing gate failed: unconstrained_internal_endpoints count missing from $timing_rpt."
}

# XSA exports (positional file argument per write_hw_platform syntax)
set xsa_routed [file join $output audio_routed.xsa]
write_hw_platform -fixed -include_bit -force $xsa_routed
puts "AUDIO_XSA_ROUTED: $xsa_routed"

set xsa_plain [file join $output audio.xsa]
write_hw_platform -fixed -force $xsa_plain
puts "AUDIO_XSA: $xsa_plain"

# Sanity: required artifacts exist
foreach f [list $xsa_routed $xsa_plain $timing_rpt $util_rpt $methodology_rpt] {
    if {![file exists $f]} {
        error "Expected output missing: $f"
    }
}
puts "AUDIO_REBUILD_OK"
close_project
