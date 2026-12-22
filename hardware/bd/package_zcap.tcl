set repo [file normalize [file join [file dirname [info script]] ../..]]
set package_dir [file join $repo build iprepo zcap_core]
set package_project [file join $repo build zcap_package_[pid]]
create_project zcap_package $package_project -part xc7z020clg400-2
set_property source_mgmt_mode All [current_project]
add_files -norecurse [list [file join $repo hardware rtl zcap_core.sv] [file join $repo hardware rtl zcap_ip.v]]
set_property top zcap_ip [current_fileset]
update_compile_order -fileset sources_1
ipx::package_project -root_dir $package_dir -vendor undergraduate.local -library ip -taxonomy /UserIP -import_files
set core [ipx::current_core]
set_property name zcap_core $core
set_property version 1.0 $core
set_property description {AX7Z020 deterministic digital capture and threshold event marker} $core
foreach name {s_axi m_axis} {
    set interface [ipx::get_bus_interfaces -quiet $name -of_objects $core]
    if {[llength $interface] != 1} {error "Missing packaged capture interface $name"}
    ipx::associate_bus_interfaces -busif $name -clock aclk $core
}
set control [ipx::get_bus_interfaces s_axi -of_objects $core]
set protocol [ipx::get_bus_parameters -quiet PROTOCOL -of_objects $control]
if {$protocol eq ""} {set protocol [ipx::add_bus_parameter PROTOCOL $control]}
set_property value AXI4LITE $protocol
ipx::check_integrity $core
ipx::save_core $core
puts "ZCAP_IP_PACKAGED: [file join $package_dir component.xml]"
close_project
file delete -force $package_project
