# Vivado integration helper for the HLS-based audio_dsp_top.
#
# Prerequisite: run hardware/rtl/hw_dsp/build_hls.ps1 -Flow csynth (or let
# CI run it) so build/hls/audio_dsp_core/hls/impl/ip/hdl/verilog exists and
# build/hls/audio_dsp_core/audio_dsp_core.zip is exported.
#
# Recommended BD integration (module reference; mirrors audio_ctrl_top):
#
#   source [file join $repo hardware rtl hw_dsp audio_dsp_ip.tcl]
#   audio_dsp_add_sources
#   ...
#   set audio_dsp [create_bd_cell -type module -reference audio_dsp_top audio_dsp]
#   # interfaces exposed: s_axi (AXI4-Lite), s_axis / m_axis (AXI4-Stream)
#   # clock/reset: s_axi_aclk, s_axi_aresetn
#   # address: assign_bd_address -offset 0x40010000 -range 0x00010000 ...
#
# Optional standalone HLS IP repo (if a BD wants the raw core cell
# `xilinx.com:hls:audio_dsp_core:1.0` instead of the wrapper):
#
#   audio_dsp_add_ip_repo
#
# Both procs resolve the HLS export directory from $env:AUDIO_DSP_HLS_DIR when
# set, otherwise <repo>/build/hls/audio_dsp_core.

# Capture this script's directory at source time (info script is dynamic
# inside procs called from other scripts).
set ::AUDIO_DSP_IP_SCRIPT_DIR [file dirname [file normalize [info script]]]

proc audio_dsp_hls_dir {} {
    if {[info exists ::env(AUDIO_DSP_HLS_DIR)] && $::env(AUDIO_DSP_HLS_DIR) ne ""} {
        return [file normalize $::env(AUDIO_DSP_HLS_DIR)]
    }
    set here $::AUDIO_DSP_IP_SCRIPT_DIR
    set repo [file normalize [file join $here .. .. ..]]
    return [file join $repo build hls audio_dsp_core]
}

proc audio_dsp_ip_dir {} {
    set d [file join [audio_dsp_hls_dir] hls impl ip]
    if {![file exists [file join $d component.xml]]} {
        error "HLS export IP not found at $d (run hardware/rtl/hw_dsp/build_hls.ps1 -Flow csynth first)"
    }
    return $d
}

# Add the thin wrapper and the HLS-generated core RTL to the current project's
# sources so the BD module reference `audio_dsp_top` resolves and exposes the
# s_axi / s_axis / m_axis interfaces from the X_INTERFACE_* attributes.
proc audio_dsp_add_sources {} {
    set here $::AUDIO_DSP_IP_SCRIPT_DIR
    set wrapper [file join $here audio_dsp_top.sv]
    if {![file exists $wrapper]} {
        error "Missing wrapper source: $wrapper"
    }
    set vdir [file join [audio_dsp_ip_dir] hdl verilog]
    set core_v [lsort [concat \
        [glob -nocomplain -directory $vdir *.v] \
        [glob -nocomplain -directory $vdir *.vh]]]
    if {[llength $core_v] == 0} {
        error "No HLS core Verilog sources in $vdir"
    }
    add_files -norecurse [concat [list $wrapper] $core_v]
    return [concat [list $wrapper] $core_v]
}

# Register the exported HLS IP directory as an IP repository so Vivado can
# instantiate `xilinx.com:hls:audio_dsp_core:1.0` as a standalone cell.
proc audio_dsp_add_ip_repo {} {
    set ipdir [audio_dsp_ip_dir]
    set cur [get_property ip_repo_paths [current_project]]
    if {[lsearch -exact $cur $ipdir] < 0} {
        set_property ip_repo_paths [concat $cur [list $ipdir]] [current_project]
    }
    update_ip_catalog
    return $ipdir
}
