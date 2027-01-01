# Recreate the AX7Z020 capture design with Vivado 2026.2.
set bd_dir [file dirname [file normalize [info script]]]
set repo [file normalize [file join $bd_dir ../..]]
set output [file join $repo build vivado]
set build_bitstream [expr {$argv eq {--bitstream}}]
if {[llength $argv] && !$build_bitstream} {
    error {Usage: vivado -mode batch -source hardware/bd/rebuild.tcl [-tclargs --bitstream]}
}
if {[version -short] ne "2026.2"} {
    error {This design requires Vivado 2026.2.}
}
if {[get_projects -quiet] ne "" || [file exists [file join $output zcap.xpr]]} {
    error "Use a fresh Vivado session and a clean $output directory."
}

source [file join $bd_dir package_zcap.tcl]
set_param board.repoPaths [linsert [get_param board.repoPaths] 0 [file join $bd_dir boards]]
create_project zcap $output -part xc7z020clg400-2
set_property BOARD_PART undergraduate.local:ax7z020_non_b:part0:1.0 [current_project]
set_property ip_repo_paths [list [file join $repo build iprepo]] [current_project]
update_ip_catalog

source [file join $bd_dir zcap_bd.tcl]
set design [get_files zcap.bd]
generate_target all $design
set wrapper [make_wrapper -files $design -top]
add_files -norecurse $wrapper
set_property top zcap_wrapper [current_fileset]
update_compile_order -fileset sources_1
puts "ZCAP_PROJECT: [file join $output zcap.xpr]"

if {$build_bitstream} {
    launch_runs impl_1 -to_step write_bitstream -jobs 6
    wait_on_run impl_1
    set status [get_property STATUS [get_runs impl_1]]
    if {$status ne "write_bitstream Complete!"} {
        error "Implementation failed: $status"
    }
    open_run impl_1
    set xsa [file join $output zcap_routed.xsa]
    write_hw_platform -fixed -include_bit -file $xsa
    puts "ZCAP_XSA: $xsa"
    set xsa_plain [file join $output zcap.xsa]
    if {[catch {write_hw_platform -fixed -file $xsa_plain} err]} {
        puts "WARNING: could not write $xsa_plain: $err"
    } else {
        puts "ZCAP_XSA_PLAIN: $xsa_plain"
    }
}
