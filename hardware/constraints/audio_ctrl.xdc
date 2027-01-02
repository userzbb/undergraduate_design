# AX7Z020 (non-B) + AC7Z020, PL Bank 35 LEDs LED1..LED4.
# LEDs are active low: driven from audio_ctrl_top/led_n (led_n = ~LEDS[3:0]).
# Bank 35 defaults to 3.3 V (VCCIO35); if J28/J29 change the Bank 35 voltage,
# update the IOSTANDARD below to match (LVCMOS25 / LVCMOS18).
set_property PACKAGE_PIN J14 [get_ports {led_n[0]}]
set_property PACKAGE_PIN K14 [get_ports {led_n[1]}]
set_property PACKAGE_PIN J18 [get_ports {led_n[2]}]
set_property PACKAGE_PIN H18 [get_ports {led_n[3]}]
set_property IOSTANDARD LVCMOS33 [get_ports {led_n[*]}]

# The only PL external pins are led_n[3:0]; PS MIO peripherals (UART1, GEM0,
# SD0, DDR) are configured inside the PS7 and must not be constrained here.
# The PL clock is PS7 FCLK_CLK0 = 100 MHz, generated and constrained inside the
# block design (processing_system7 + proc_sys_reset); no create_clock is needed
# in this XDC, and all PL endpoints are synchronous to that single clock.
