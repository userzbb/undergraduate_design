# gen_sdt.tcl - drive SDTGen set_dt_param/generate_sdt with a board DTSI.
#
# Usage:
#   sdtgen gen_sdt.tcl -xsa_path <file.xsa> -outdir <dir> [-user_dts <file.dtsi> ...]
#
# SDTGen's native argument parsing rejects backslash-escaped Windows paths, so
# callers pass forward-slash absolute paths.

proc usage {} {
    puts stderr "usage: sdtgen gen_sdt.tcl -xsa_path <file.xsa> -outdir <dir> \[-user_dts <file.dtsi> ...\]"
    exit 1
}

set xsa_path ""
set outdir "./sdt_output"
set user_dts [list]

for {set i 0} {$i < $argc} {incr i} {
    switch -- [lindex $argv $i] {
        "-xsa_path" {
            if {$i + 1 >= $argc} { usage }
            incr i
            set xsa_path [lindex $argv $i]
        }
        "-outdir" {
            if {$i + 1 >= $argc} { usage }
            incr i
            set outdir [lindex $argv $i]
        }
        "-user_dts" {
            while {$i + 1 < $argc && ![string match "-*" [lindex $argv [expr {$i + 1}]]]} {
                incr i
                lappend user_dts [lindex $argv $i]
            }
        }
        default {
            puts stderr "ERROR: unknown option: [lindex $argv $i]"
            usage
        }
    }
}

if {$xsa_path eq ""} {
    puts stderr "ERROR: -xsa_path is required"
    exit 1
}
if {![file exists $xsa_path]} {
    puts stderr "ERROR: XSA file not found: $xsa_path"
    exit 1
}
foreach d $user_dts {
    if {[string match "*/*" $d] && ![file exists $d]} {
        puts stderr "ERROR: user_dts file not found: $d"
        exit 1
    }
}

set params [list -xsa $xsa_path -dir $outdir]
if {[llength $user_dts] > 0} {
    lappend params -user_dts {*}$user_dts
}

puts "INFO: set_dt_param $params"
set_dt_param {*}$params
generate_sdt
puts "INFO: SDT generated in $outdir"
