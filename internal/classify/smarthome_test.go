package classify

import (
	"slices"
	"testing"
)

// Smart home devices are told apart by what they do, from every source that
// says it: HomeKit and Matter announcements, UPnP, product names and models,
// and the words of their names.
func TestSmartHomeKinds(t *testing.T) {
	cases := []struct {
		name   string
		in     Input
		want   string
		reason string // one of the reasons given, when set
	}{
		// What the device announces.
		{"HomeKit lightbulb", Input{Kind: "client", Services: []string{"_hap._tcp", "hap:ci=5"}}, SmartLight, "mdns:hap:ci=5"},
		{"HomeKit outlet", Input{Kind: "client", Services: []string{"_hap._tcp", "hap:ci=7"}}, SmartPlug, ""},
		{"HomeKit switch", Input{Kind: "client", Services: []string{"_hap._tcp", "hap:ci=8"}}, SmartSwitch, ""},
		{"HomeKit thermostat", Input{Kind: "client", Services: []string{"_hap._tcp", "hap:ci=9"}}, Thermostat, ""},
		{"HomeKit sensor", Input{Kind: "client", Services: []string{"_hap._tcp", "hap:ci=10"}}, Sensor, ""},
		{"HomeKit bridge stays a hub", Input{Kind: "client", Services: []string{"_hap._tcp", "hap:ci=2"}}, SmartHome, ""},
		{"Matter dimmable light", Input{Kind: "client", Services: []string{"_matterc._udp", "matter:dt=257"}}, SmartLight, "mdns:matter:dt=257"},
		{"Matter plug-in unit", Input{Kind: "client", Services: []string{"matter:dt=266"}}, SmartPlug, ""},
		{"Matter contact sensor", Input{Kind: "client", Services: []string{"matter:dt=21"}}, Sensor, ""},
		{"Matter thermostat", Input{Kind: "client", Services: []string{"matter:dt=769"}}, Thermostat, ""},
		{"Matter, paired (no type announced)", Input{Kind: "client", Services: []string{"_matter._tcp"}}, SmartHome, ""},
		{"WeMo switch (UPnP)", Input{Kind: "client", Services: []string{"upnp:controllee"}, Vendor: "Belkin International Inc."}, SmartPlug, "upnp:controllee"},
		{"WeMo light switch (UPnP)", Input{Kind: "client", Services: []string{"upnp:lightswitch"}}, SmartSwitch, ""},

		// Products that name what they are.
		{"Shelly Plug S", Input{Kind: "client", Hostname: "shellyplug-s-C8C9A3", Vendor: "Espressif Inc."}, SmartPlug, "hostname:shellyplug-s-C8C9A3"},
		{"Shelly 1PM", Input{Kind: "client", Hostname: "shelly1pm-84CCA8", Vendor: "Espressif Inc."}, SmartSwitch, ""},
		{"Shelly Plus 1", Input{Kind: "client", Hostname: "shellyplus1-a8032ab12345", Vendor: "Espressif Inc."}, SmartSwitch, ""},
		{"Shelly Dimmer 2", Input{Kind: "client", Hostname: "shellydimmer2-E09806", Vendor: "Espressif Inc."}, SmartSwitch, ""},
		{"Shelly H&T", Input{Kind: "client", Hostname: "shellyht-6A8F12", Vendor: "Espressif Inc."}, Sensor, ""},
		{"Shelly Pro 4PM by its name", Input{Kind: "client", Hostname: "shelly-luz-f1", Model: "Shelly Pro 4PM", Vendor: "Shelly"}, SmartSwitch, ""},
		{"Shelly Plug S by its name", Input{Kind: "client", Hostname: "tomada-cozinha", Model: "Shelly Plug S", Vendor: "Shelly"}, SmartPlug, ""},
		{"Shelly Bulb", Input{Kind: "client", Hostname: "shellybulb-7D7B3C", Vendor: "Espressif Inc."}, SmartLight, ""},
		{"Kasa plug", Input{Kind: "client", Hostname: "HS103", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD.", OpenPorts: []int{9999}}, SmartPlug, ""},
		{"Kasa bulb", Input{Kind: "client", Hostname: "KL130", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD."}, SmartLight, ""},
		{"Kasa wall switch", Input{Kind: "client", Hostname: "HS200", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD."}, SmartSwitch, ""},
		{"Tapo plug", Input{Kind: "client", Hostname: "P110", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD."}, SmartPlug, ""},
		{"Tapo bulb", Input{Kind: "client", Hostname: "L530", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD."}, SmartLight, ""},
		{"Meross plug", Input{Kind: "client", Hostname: "Meross_Smart_Plug", Vendor: "Espressif Inc."}, SmartPlug, ""},
		{"WiZ bulb", Input{Kind: "client", Hostname: "wiz_6c29a1", Vendor: "Espressif Inc."}, SmartLight, ""},
		{"LIFX bulb", Input{Kind: "client", Hostname: "LIFX-Bulb-d073d5", Vendor: "LIFX"}, SmartLight, ""},
		{"Nest thermostat", Input{Kind: "client", Hostname: "Nest-Learning-Thermostat-3rd-Gen", Vendor: "Nest Labs Inc."}, Thermostat, ""},
		{"ecobee", Input{Kind: "client", Hostname: "ecobee-thermostat", Vendor: "ecobee inc"}, Thermostat, ""},

		// A smart home device's own name.
		{"ESP lamp", Input{Kind: "client", Hostname: "living-room-lamp", Vendor: "Espressif Inc."}, SmartLight, "hostname:living-room-lamp"},
		{"Tuya light strip", Input{Kind: "client", Hostname: "kitchen_led_strip", Vendor: "Tuya Smart Inc."}, SmartLight, ""},
		{"ESP door sensor", Input{Kind: "client", Hostname: "garage-door-sensor", Vendor: "Espressif Inc."}, Sensor, ""},
		{"ESPHome light switch", Input{Kind: "client", Hostname: "hall-light-switch", Services: []string{"_esphomelib._tcp"}}, SmartSwitch, ""},
		{"ESPHome without a telling name", Input{Kind: "client", Hostname: "esphome-node-1", Services: []string{"_esphomelib._tcp"}}, SmartHome, ""},
		{"Portuguese names", Input{Kind: "client", Hostname: "luz-sala", Vendor: "Espressif Inc."}, SmartLight, ""},
		{"Portuguese plug", Input{Kind: "client", Hostname: "tomada-quarto", Vendor: "Tuya Smart Inc."}, SmartPlug, ""},
		{"ESP32 sensor", Input{Kind: "client", Hostname: "esp-sensor-01", Model: "ESP32-C3 (ESPHome)", Services: []string{"_esphomelib._tcp"}}, Sensor, ""},
		{"Tuya plug", Input{Kind: "client", Hostname: "tuya-plug-01", Model: "Smart Plug 16A", Vendor: "Tuya Smart Inc."}, SmartPlug, ""},
		{"Hue bridge stays a hub", Input{Kind: "client", Hostname: "Philips-hue", Services: []string{"_hue._tcp"}, Vendor: "Signify Netherlands B.V."}, SmartHome, ""},
		{"Tasmota plug", Input{Kind: "client", Hostname: "tasmota-plug-office", Vendor: "Espressif Inc."}, SmartPlug, ""},

		// Words alone make nothing a smart home device.
		{"a PC named after its room's lamp", Input{Kind: "client", Hostname: "lamp-desktop", DHCPVendor: "MSFT 5.0"}, Computer, ""},
		{"a switch read over SNMP", Input{Kind: "device", Role: "switch", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD.", Model: "TL-SG108E"}, Switch, ""},
		{"a TP-Link router is no plug", Input{Kind: "client", Hostname: "Archer-C6", Vendor: "TP-LINK TECHNOLOGIES CO.,LTD.", OpenPorts: []int{80, 443}}, AccessPoint, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Classify(c.in)
			if r.Type != c.want {
				t.Fatalf("type = %q, want %q (reasons %v)", r.Type, c.want, r.Reasons)
			}
			if c.reason != "" && !slices.Contains(r.Reasons, c.reason) {
				t.Errorf("reasons %v, want %q among them", r.Reasons, c.reason)
			}
		})
	}
}
