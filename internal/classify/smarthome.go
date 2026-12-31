package classify

import (
	"regexp"
	"slices"
	"strings"
)

// Smart home devices by what they do: a light, an outlet, a wall switch, a
// sensor or a thermostat. The rest (a hub, a bridge, a robot) stays
// SmartHome.

// homeKitCategories: HomeKit accessory categories (the ci key of _hap._tcp,
// announced while paired too).
var homeKitCategories = map[string]string{
	"5":  SmartLight,
	"7":  SmartPlug,
	"8":  SmartSwitch,
	"15": SmartSwitch, // programmable switch (a button)
	"9":  Thermostat,
	"10": Sensor,
	"17": Camera,
	"18": Camera, // video doorbell
	"21": AirConditioner,
}

// matterDeviceTypes: Matter device type ids (the DT key of _matterc._udp,
// announced while the device can be commissioned).
var matterDeviceTypes = map[string]string{
	"256": SmartLight, "257": SmartLight, "268": SmartLight, "269": SmartLight, // on/off, dimmable, color
	"266": SmartPlug, "267": SmartPlug, // on/off and dimmable plug-in units
	"259": SmartSwitch, "260": SmartSwitch, "261": SmartSwitch, "15": SmartSwitch, // light switches, generic switch
	"769": Thermostat,
	"21":  Sensor, "44": Sensor, "67": Sensor, "118": Sensor, // contact, air quality, water leak, smoke/CO
	"262": Sensor, "263": Sensor, "770": Sensor, "773": Sensor, "774": Sensor, "775": Sensor, // light, occupancy, temperature, pressure, flow, humidity
	"114": AirConditioner,
}

// upnpAccessories: UPnP device types of home automation gear (WeMo).
var upnpAccessories = map[string]string{
	"controllee":  SmartPlug,
	"insight":     SmartPlug,
	"lightswitch": SmartSwitch,
	"dimmer":      SmartSwitch,
	"sensor":      Sensor,
}

// word matches one of the words of alternatives alone: not inside another
// word, with "-", "_", "." or a space around it (hostnames join words that
// way).
func word(alternatives string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^a-z0-9])(?:` + alternatives + `)(?:[^a-z0-9]|$)`)
}

// accessoryProducts: products whose name or model says what they are (the
// default hostname of a Shelly, a TP-Link Kasa or Tapo model).
var accessoryProducts = []struct {
	re   *regexp.Regexp
	typ  string
	only string // the rule applies only to devices of this brand
}{
	// Shelly: the model in its hostname (shellyplug-s-…) or its name (Shelly Pro 4PM).
	{re: regexp.MustCompile(`\bshelly[ _-]?(plus[ _-]?)?plug`), typ: SmartPlug},
	{re: regexp.MustCompile(`\bshelly[ _-]?(bulb|vintage|duo|rgbw)`), typ: SmartLight},
	{re: regexp.MustCompile(`\bshelly[ _-]?(plus[ _-]?)?(ht|h&t|flood|dw|door|motion|smoke|gas)`), typ: Sensor},
	{re: regexp.MustCompile(`\bshelly[ _-]?((plus|pro|mini)[ _-]?)*(1|2|25|4|dimmer|i3|i4|em|button)`), typ: SmartSwitch},
	{re: word(`hs1\d\d|kp\d{3}|ep\d\d|p1\d\d`), typ: SmartPlug, only: "tplink"},
	{re: word(`kl\d{3}|lb\d{3}|l5\d\d|l6\d\d|l9\d\d`), typ: SmartLight, only: "tplink"},
	{re: word(`hs2\d\d|ks\d{3}|s5\d\d`), typ: SmartSwitch, only: "tplink"},
	{re: word(`mss\d{3}|meross[ _-]?smart[ _-]?plug`), typ: SmartPlug},
	{re: word(`msl\d{3}`), typ: SmartLight},
	{re: regexp.MustCompile(`\bwiz[_-][0-9a-f]{6}|\blifx|\bnanoleaf`), typ: SmartLight},
	{re: regexp.MustCompile(`\bnest[ _-]?(learning[ _-]?)?thermostat|\becobee|\btado`), typ: Thermostat},
}

// accessoryWords: words in a smart home device's name or model that say what
// it does, in English and Portuguese (the UI's languages), first match wins
// ("light sensor" is a sensor, "light switch" a switch).
var accessoryWords = []struct {
	re  *regexp.Regexp
	typ string
}{
	{word(`thermostats?|termostatos?`), Thermostat},
	{word(`sensors?|motion|contact|leak|flood|smoke|temperature|humidity|door|window|presence|occupancy`), Sensor},
	{word(`switch(es)?|dimmers?|relays?|buttons?|interruptor(es)?|rel[eé]s?`), SmartSwitch},
	{word(`plugs?|sockets?|outlets?|power[ _-]?strip|tomadas?`), SmartPlug},
	{word(`bulbs?|lamps?|lights?|lighting|led|leds|strip|ceiling|luz|luzes|l[aâ]mpadas?|luminarias?`), SmartLight},
}

// accessory is the type a home automation device announces (HomeKit,
// Matter, UPnP) or its product name tells, with the evidence.
func accessory(s *state) (typ, reason string) {
	for _, svc := range s.in.Services {
		if v, ok := strings.CutPrefix(svc, "hap:ci="); ok && homeKitCategories[v] != "" {
			return homeKitCategories[v], "mdns:" + svc
		}
		if v, ok := strings.CutPrefix(svc, "matter:dt="); ok && matterDeviceTypes[v] != "" {
			return matterDeviceTypes[v], "mdns:" + svc
		}
		if v, ok := strings.CutPrefix(svc, "upnp:"); ok && upnpAccessories[strings.ToLower(v)] != "" {
			return upnpAccessories[strings.ToLower(v)], svc
		}
	}
	for _, rule := range accessoryProducts {
		if rule.only != "" && s.r.Brand != rule.only {
			continue
		}
		if m := rule.re.FindString(s.txt); m != "" {
			return rule.typ, evidence(s, strings.Trim(m, " -_.|"))
		}
	}
	return "", ""
}

// smartHomeKind refines a smart home device by the words of its name or
// model ("Living Room Lamp", "garage-door-sensor").
func smartHomeKind(s *state) {
	vendor := strings.ToLower(s.in.Vendor)
	if s.r.Type != SmartHome || slices.ContainsFunc(accessControlVendors, func(v string) bool { return strings.Contains(vendor, v) }) {
		return // badge readers and door controllers stay as they are
	}
	for _, rule := range accessoryWords {
		if m := rule.re.FindString(s.txt); m != "" {
			s.r.Type = rule.typ
			if reason := evidence(s, strings.Trim(m, " -_.|")); reason != "" {
				s.r.Reasons = append(s.r.Reasons, reason)
			}
			return
		}
	}
}
