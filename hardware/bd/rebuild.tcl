# Rebuild the AX7Z020 audio-pl hardware (audio_ctrl AXI4-Lite LED controller)
# with Vivado 2026.2 in batch mode.
#
# Usage (from the repository root):
#   vivado -mode batch -source hardware/bd/rebuild.tcl -tclargs --bitstream
#
# Outputs (all under build/vivado, repo-relative):
#   audio_routed.xsa  - fixed XSA including the bitstream
#   audio.xsa         - fixed XSA without the bitstream (SDT handoff)
#   audio_timing.rpt  - post-implementation timing summary
#   audio_utilization.rpt - post-implementation utilization report
#
# Gates: WNS >= 0 and no unconstrained internal endpoints.
# All paths are resolved relative to this script; no machine-specific paths.

set bd_dir [file dirname [file normalize [info script]]]
set repo [file normalize [file join $bd_dir ../..]]
set output [file join $repo build vivado]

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

# RTL and constraints
add_files -norecurse [list [file join $repo hardware rtl audio_ctrl audio_ctrl_top.sv]]
add_files -fileset constrs_1 -norecurse [list [file join $repo hardware constraints audio_ctrl.xdc]]

# Block design (PS7 + AXI Interconnect + audio_ctrl)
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
report_timing_summary -delay_type min_max -report_unconstrained -max_paths 10 -file $timing_rpt
report_utilization -file $util_rpt

# Timing gate: WNS >= 0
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
foreach f [list $xsa_routed $xsa_plain $timing_rpt $util_rpt] {
    if {![file exists $f]} {
        error "Expected output missing: $f"
    }
}
puts "AUDIO_REBUILD_OK"
close_project
