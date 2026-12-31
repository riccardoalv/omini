package notify

import (
	"net/url"
	"strings"
	"time"

	"github.com/riccardoalv/omini/internal/topology"
)

// DeviceCard is what Omini knows about the device an alert is about, so a
// message says which machine it is and where to find it.
type DeviceCard struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Type        string     `json:"type,omitempty"`   // in the reader's language
	Vendor      string     `json:"vendor,omitempty"` // brand, else the MAC's vendor
	Model       string     `json:"model,omitempty"`
	OS          string     `json:"os,omitempty"`
	IP          string     `json:"ip,omitempty"`
	MAC         string     `json:"mac,omitempty"`
	ConnectedTo string     `json:"connected_to,omitempty"` // "core-sw1 · Port 3", "ap-lobby · IOT"
	Online      bool       `json:"online"`
	LastSeen    *time.Time `json:"last_seen,omitempty"` // offline: when it was last present
	URL         string     `json:"url,omitempty"`       // the device on Omini's map
}

// Item is one alert of a card.
type Item struct {
	Severity string `json:"severity"`
	Label    string `json:"label"`  // what happened ("Memory almost full")
	Detail   string `json:"detail"` // the numbers ("Memory at 98%.")
}

// Context is what a message can say beyond the alerts: the map (the devices'
// details) and Omini's address (links). Both optional.
type Context struct {
	Topology *topology.Topology
	BaseURL  string // e.g. http://omini.lan:8080
	Now      time.Time
}

// nodeURL links a node on the map ("" without Omini's address).
func nodeURL(base, id string) string {
	if base == "" || id == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/?node=" + url.QueryEscape(id)
}

// cards indexes a map's nodes and where each hangs from.
type cards struct {
	nodes  map[string]topology.Node
	uplink map[string]topology.Edge
	base   string
	locale string
}

func newCards(c Context, locale string) *cards {
	k := &cards{nodes: map[string]topology.Node{}, uplink: map[string]topology.Edge{}, base: c.BaseURL, locale: locale}
	if c.Topology == nil {
		return k
	}
	for _, n := range c.Topology.Nodes {
		k.nodes[n.ID] = n
	}
	for _, e := range c.Topology.Edges {
		if _, ok := k.uplink[e.Target]; !ok && e.Kind != topology.EdgeVPN {
			k.uplink[e.Target] = e
		}
	}
	return k
}

// card describes a node (nil when the map does not have it).
func (k *cards) card(id string) *DeviceCard {
	n, ok := k.nodes[id]
	if !ok {
		return nil
	}
	c := &DeviceCard{
		ID: n.ID, Name: n.Label, OS: n.OS, IP: n.IP, MAC: n.MAC,
		Online: n.Online, LastSeen: n.LastSeen, URL: nodeURL(k.base, n.ID),
	}
	if t := n.Type; t != "" && t != "unknown" {
		c.Type = localeOf(typeNames, k.locale)[t]
	} else if n.Kind == topology.KindSegment || n.Kind == topology.KindUnmanaged {
		c.Type = localeOf(typeNames, k.locale)["segment"]
	}
	c.Vendor = n.Brand
	if c.Vendor == "" {
		c.Vendor = n.Vendor
	}
	c.Model = n.Model
	if c.Model == "" && n.Device != nil && n.Device.Model != nil {
		c.Model = *n.Device.Model
	}
	if c.MAC == "" && n.Device != nil && len(n.Device.MACs) > 0 {
		c.MAC = string(n.Device.MACs[0])
	}
	if c.IP == "" && n.Device != nil && len(n.Device.IPs) > 0 {
		c.IP = n.Device.IPs[0]
	}
	c.ConnectedTo = k.connectedTo(n)
	if n.Online {
		c.LastSeen = nil
	}
	return c
}

// connectedTo names where a node hangs: its parent and the port (or the
// Wi-Fi network) it uses.
func (k *cards) connectedTo(n topology.Node) string {
	parent, port := n.ParentID, n.Port
	if n.SSID != "" {
		port = n.SSID
	}
	if parent == "" {
		if e, ok := k.uplink[n.ID]; ok {
			parent = e.Source
			if port == "" {
				port = e.SourcePort
			}
		}
	}
	if parent == "" || strings.HasPrefix(parent, "wan:") {
		return ""
	}
	p, ok := k.nodes[parent]
	if !ok {
		return ""
	}
	name := p.Label
	if l := p.PortLabels[port]; l != "" {
		port = l
	}
	if port == "" {
		return name
	}
	return name + " · " + port
}

// typeNames name the device types (the UI's "types", kept in step).
var typeNames = map[string]map[string]string{
	"en": {
		"solar_inverter": "Solar inverter", "ip_phone": "IP phone", "ups": "UPS", "wan": "Internet uplink",
		"app": "App", "air_conditioner": "Air conditioner", "firewall": "Firewall", "router": "Router",
		"switch": "Switch", "ap": "Access point", "server": "Server", "nas": "NAS / storage",
		"hypervisor": "Hypervisor", "virtual_machine": "Virtual machine", "computer": "Computer",
		"phone": "Phone", "tablet": "Tablet", "tv": "TV", "media_player": "Media player", "speaker": "Speaker",
		"printer": "Printer", "3d_printer": "3D printer", "camera": "Camera", "nvr": "Video recorder", "smart_home": "Smart home device", "appliance": "Appliance",
		"smart_light": "Smart light", "smart_plug": "Smart plug", "smart_switch": "Smart switch", "sensor": "Sensor", "thermostat": "Thermostat",
		"game_console": "Game console", "wearable": "Wearable", "segment": "Unmanaged segment",
		"container": "Container", "virtual_network": "Container network",
	},
	"pt-BR": {
		"solar_inverter": "Inversor solar", "ip_phone": "Telefone IP", "ups": "Nobreak", "wan": "Link de internet",
		"app": "Aplicativo", "air_conditioner": "Ar-condicionado", "firewall": "Firewall", "router": "Roteador",
		"switch": "Switch", "ap": "Access point", "server": "Servidor", "nas": "NAS / armazenamento",
		"hypervisor": "Hypervisor", "virtual_machine": "Máquina virtual", "computer": "Computador",
		"phone": "Celular", "tablet": "Tablet", "tv": "TV", "media_player": "Media player", "speaker": "Caixa de som",
		"printer": "Impressora", "3d_printer": "Impressora 3D", "camera": "Câmera", "nvr": "Gravador de vídeo", "smart_home": "Casa inteligente", "appliance": "Eletrodoméstico",
		"smart_light": "Lâmpada inteligente", "smart_plug": "Tomada inteligente", "smart_switch": "Interruptor inteligente", "sensor": "Sensor", "thermostat": "Termostato",
		"game_console": "Videogame", "wearable": "Vestível", "segment": "Segmento não gerenciado",
		"container": "Contêiner", "virtual_network": "Rede de contêineres",
	},
}

// tips say what to do about each rule (the UI's "insights.tips", kept in step).
var tips = map[string]map[string]string{
	"en": {
		"device_offline":         "Check that it is powered and connected; if it is, check the integration's address and credentials.",
		"integration_failed":     `Open the integration and press "Test connection": the message says what is wrong.`,
		"wan_down":               "Check the modem and the cable to it, or call your provider.",
		"wan_degraded":           "Loss or high latency: restart the modem, or check the line with your provider.",
		"duplicate_ip":           "Two devices use the same address: give one a DHCP reservation or another static IP.",
		"update_pending":         "Install the update from the device's own interface when it suits you.",
		"disk_full":              "Delete old files, logs or snapshots, or grow the disk.",
		"hot_cpu":                "Check the fans and the airflow around it.",
		"high_cpu":               "It has stayed high for minutes: see which process uses it on the device itself.",
		"high_memory":            "See what uses the memory; a cache that frees itself is not a problem.",
		"slow_uplink":            "Check the cable (all 8 wires) and both ports: they should reach {limit}.",
		"interface_errors":       "Usually a bad cable or connector: replace the cable first.",
		"interface_errors_radio": "Usually interference or a weak signal: look for other networks on its channel and for clients far from it.",
		"weak_wifi":              "Move it closer to the access point, or add one near it.",
		"saturated_link":         "The link is full: find who uses it in Flows, or upgrade the link.",
		"unmanaged_switch":       "Several devices behind one port: a small switch or hub is there.",
		"unknown_neighbor":       "A device announces itself but Omini has no integration for it.",
		"new_device":             "If you do not know it, look at its vendor and where it is connected.",
		"fast_ethernet":          "Many cameras, printers and TVs only do 100 Mbps; otherwise check the cable (all 8 wires) and the port.",
		"integration_available":  "Add the integration in Integrations → Add integration.",
		"link_flapping":          "Replace the cable, or fix the speed on both ends instead of auto-negotiation.",
		"half_duplex":            "Set both ends to auto-negotiation (or to the same fixed speed and full-duplex).",
		"device_rebooted":        "A power cut, a crash or an update: check its logs if it was not planned.",
		"sfp_low_rx":             "Clean the fiber connectors and check the fiber is not bent; check the module on the other end.",
		"dhcp_pool_full":         "Widen the DHCP range or shorten the lease time.",
		"sfp_hot":                "Check the airflow around the switch, and that the module suits the fiber and distance.",
		"lag_member_down":        "Check the cable and both ends of that port; a LAG member must match on both switches.",
		"stp_root_changed":       "A new switch may have won the election, or the old root or its link went down: set the root priority on your core switch.",
		"loop":                   "A loop floods the network with copies of every broadcast until it stops working: unplug the cable named above. To keep a spare cable, turn on spanning tree (RSTP) on your switches or make the cables a LAG.",
		"config_changed":         "If nobody you know made it, compare the versions and check who has access to the device.",
		"dns_bypass":             "Set its DNS to your server, or block outgoing DNS (ports 53 and 853) on the router for everyone but your DNS server.",
		"upload_unusual":         "Check what it sent in its panel, under Where it goes: a camera or TV uploading, or an unexpected backup, are the usual causes.",
		"lan_scan":               "A network scanner (yours?) is normal; otherwise check the device: it may be infected.",
		"infra_dynamic_ip":       "Reserve its IP on the device's panel, or every one at once in the map menu's DNS & DHCP tab.",
		"iot_with_trusted":       "Cameras, TVs and smart plugs seldom get updates. Create an IoT VLAN in the map menu's VLANs tab and move them to it, so they cannot reach the rest.",
		"high_swap":              "See what uses the memory on the device, stop what is not needed, or add memory.",
		"hot_sensor":             "Check the fans, the dust and the airflow around it; a disk that stays hot wears out sooner.",
		"wifi_open":              "Set WPA2 or WPA3 with a password on the access point or controller; a guest network can stay open if it is in a VLAN of its own.",
		"reboot_pending":         "Restart it when a short outage suits you, from the device's own interface.",
		"vpn_down":               "Check the other end of the tunnel and the internet there; a changed address or key also stops it.",
		"service_stopped":        "Start it again from the device's own interface and check its logs to see why it stopped.",
		"wifi_channel_conflict":  "Press Resolve on the alert in Omini: it moves the fewest access points to 1, 6 or 11, one at a time. Those on automatic channel are left to their controller.",
		"port_forward":           "Make sure the service behind it is up to date and must be reachable from the internet; a VPN is safer for your own access.",
		"upnp_forward":           "A device opened it without you. If you do not need it, turn UPnP off on the router (or for this device).",
		"firewall_states_full":   "Raise the state table limit, or look for a device opening many connections.",
		"insecure_service":       "Turn it off on the device, or use SSH, SFTP or HTTPS instead.",
		"new_devices_burst":      "A visitor, a new appliance... or someone who should not be on your network.",
		"discovery_limited":      "See Integrations → Network scan: what is missing and how to fix it (usually network_mode: host).",
		"dhcp_no_offer":          "Check the router's DHCP server is on, and the cable from this network to it.",
		"dhcp_rogue":             "Find the device with that address and MAC (often a home router plugged in by a LAN port) and turn its DHCP off.",
		"dns_down":               "Check the DNS server is running and has internet access; the DHCP may hand out another one meanwhile.",
		"dns_slow":               "Check its upstream servers and its load.",
		"dns_local":              "Check the DNS server knows the local domain (DHCP host names, local records).",
		"vlan_unknown":           "Add it to the network's VLANs in Omini, or delete it from the device.",

		// Each insecure service (the alert's key).
		"insecure_service_ftp":           "FTP sends the password in clear text: turn it off on the device, or use SFTP (over SSH) or FTPS instead.",
		"insecure_service_telnet":        "Telnet sends the password in clear text: turn it off on the device and use SSH instead.",
		"insecure_service_http":          "Its admin page is only on plain HTTP: turn HTTPS on in the device, and turn HTTP off or redirect it.",
		"insecure_service_vnc":           "VNC sends the screen, and often a weak password, unencrypted: set a strong password and reach it through SSH or a VPN, or turn it off.",
		"insecure_service_docker":        "Anyone who reaches this port controls Docker, and with it the whole host as root: close port 2375, or protect the API with TLS (port 2376, with client certificates); use the local socket or SSH instead.",
		"insecure_service_redis":         "Redis asks for no password by default and anyone can read and write all of it: bind it to localhost (or a private Docker network), keep protected mode on or set requirepass, or close the port.",
		"insecure_service_memcached":     "Memcached has no password: anyone can read and change what it caches. Bind it to localhost (-l 127.0.0.1) or a private Docker network, or close the port.",
		"insecure_service_elasticsearch": "Before version 8, Elasticsearch asks for no password by default: anyone can read and delete its indices. Turn its security on (xpack.security), bind it to localhost, or close the port.",
		"insecure_service_mongodb":       "MongoDB often runs without a password in older or Docker setups: anyone can read and delete its databases. Turn authorization on, bind it to localhost (bindIp), or close the port.",
		"insecure_service_ipmi":          "IPMI on the network lets attackers fetch password hashes and, on some boards, log in without one: keep the management port on a network of its own, change the default password, and turn IPMI over LAN off if you do not use it.",
		"insecure_service_tr069":         "TR-069 is your provider's remote management of the router; open on the local network it has been the way in of many attacks. Turn TR-069 (CWMP) off on the LAN side, or ask your provider to.",
	},
	"pt-BR": {
		"device_offline":         "Veja se está ligado e conectado; se estiver, confira o endereço e as credenciais da integração.",
		"integration_failed":     `Abra a integração e clique em "Testar conexão": a mensagem diz o que está errado.`,
		"wan_down":               "Confira o modem e o cabo até ele, ou ligue para o provedor.",
		"wan_degraded":           "Perda ou latência alta: reinicie o modem ou verifique a linha com o provedor.",
		"duplicate_ip":           "Dois dispositivos usam o mesmo endereço: dê a um deles uma reserva de DHCP ou outro IP fixo.",
		"update_pending":         "Instale a atualização pela interface do próprio equipamento quando for oportuno.",
		"disk_full":              "Apague arquivos, logs ou snapshots antigos, ou aumente o disco.",
		"hot_cpu":                "Confira os ventiladores e a circulação de ar em volta.",
		"high_cpu":               "Está alta há alguns minutos: veja no próprio equipamento qual processo está usando.",
		"high_memory":            "Veja o que está usando a memória; cache que se libera sozinho não é problema.",
		"slow_uplink":            "Confira o cabo (os 8 fios) e as duas portas: devem chegar a {limit}.",
		"interface_errors":       "Quase sempre é cabo ou conector ruim: troque o cabo primeiro.",
		"interface_errors_radio": "Quase sempre é interferência ou sinal fraco: procure outras redes no mesmo canal e dispositivos longe dele.",
		"weak_wifi":              "Aproxime do access point, ou coloque um perto dele.",
		"saturated_link":         "O link está cheio: veja quem está usando em Fluxos, ou aumente o link.",
		"unmanaged_switch":       "Vários dispositivos atrás de uma porta: há um switch pequeno ou hub ali.",
		"unknown_neighbor":       "Um equipamento se anuncia, mas o Omini não tem integração para ele.",
		"new_device":             "Se não reconhecer, veja o fabricante e onde ele está conectado.",
		"fast_ethernet":          "Muitas câmeras, impressoras e TVs só fazem 100 Mbps; se não for o caso, confira o cabo (os 8 fios) e a porta.",
		"integration_available":  "Adicione a integração em Integrações → Adicionar integração.",
		"link_flapping":          "Troque o cabo, ou fixe a velocidade nas duas pontas em vez da autonegociação.",
		"half_duplex":            "Deixe as duas pontas em autonegociação (ou na mesma velocidade fixa, full-duplex).",
		"device_rebooted":        "Queda de energia, travamento ou atualização: veja os logs dele se não foi planejado.",
		"sfp_low_rx":             "Limpe os conectores da fibra e veja se ela não está dobrada; confira o módulo da outra ponta.",
		"dhcp_pool_full":         "Aumente a faixa do DHCP ou diminua o tempo de lease.",
		"sfp_hot":                "Verifique a ventilação do switch e se o módulo é adequado à fibra e à distância.",
		"lag_member_down":        "Confira o cabo e as duas pontas dessa porta; um membro do LAG precisa estar igual nos dois switches.",
		"stp_root_changed":       "Um switch novo pode ter vencido a eleição, ou a raiz antiga ou o link dela caiu: defina a prioridade de raiz no switch principal.",
		"loop":                   "Um loop inunda a rede com cópias de cada broadcast até ela parar: desconecte o cabo indicado acima. Para manter um cabo reserva, ative o spanning tree (RSTP) nos switches ou junte os cabos num LAG.",
		"config_changed":         "Se ninguém que você conhece fez isso, compare as versões e veja quem tem acesso ao equipamento.",
		"dns_bypass":             "Configure o DNS dele para o seu servidor, ou bloqueie no roteador o DNS de saída (portas 53 e 853) para todos menos o seu servidor DNS.",
		"upload_unusual":         "Veja o que ele enviou no painel, em Para onde vai: uma câmera ou TV enviando, ou um backup inesperado, são as causas mais comuns.",
		"lan_scan":               "Um scanner de rede (seu?) é normal; senão, verifique o dispositivo: ele pode estar infectado.",
		"infra_dynamic_ip":       "Fixe o IP no painel do dispositivo, ou de todos de uma vez na aba DNS e DHCP do menu do mapa.",
		"iot_with_trusted":       "Câmeras, TVs e tomadas inteligentes raramente recebem atualizações. Crie uma VLAN de IoT na aba VLANs do menu do mapa e mova-os para ela, para que não alcancem o resto.",
		"high_swap":              "Veja o que usa a memória no equipamento, pare o que não é necessário, ou aumente a memória.",
		"hot_sensor":             "Verifique as ventoinhas, a poeira e a ventilação em volta; um disco que fica quente se desgasta mais cedo.",
		"wifi_open":              "Configure WPA2 ou WPA3 com senha no access point ou controlador; uma rede de visitantes pode ficar aberta se estiver numa VLAN própria.",
		"reboot_pending":         "Reinicie-o quando uma breve interrupção não atrapalhar, pela interface do próprio equipamento.",
		"vpn_down":               "Verifique a outra ponta do túnel e a internet de lá; um endereço ou chave que mudou também a derruba.",
		"service_stopped":        "Inicie-o de novo pela interface do próprio equipamento e veja nos logs por que ele parou.",
		"wifi_channel_conflict":  "Use Resolver no alerta no Omini: ele move o mínimo de pontos de acesso para 1, 6 ou 11, um de cada vez. Os que estão em canal automático ficam com a controladora.",
		"port_forward":           "Confira que o serviço por trás dela está atualizado e precisa mesmo ser acessível pela internet; uma VPN é mais segura para o seu próprio acesso.",
		"upnp_forward":           "Um dispositivo a abriu sem você. Se não precisa dela, desligue o UPnP no roteador (ou para este dispositivo).",
		"firewall_states_full":   "Aumente o limite da tabela de states, ou procure um dispositivo abrindo muitas conexões.",
		"insecure_service":       "Desligue no equipamento, ou use SSH, SFTP ou HTTPS no lugar.",
		"new_devices_burst":      "Uma visita, um aparelho novo... ou alguém que não deveria estar na sua rede.",
		"discovery_limited":      "Veja em Integrações → Network scan o que falta e como resolver (quase sempre network_mode: host).",
		"dhcp_no_offer":          "Veja se o servidor DHCP do roteador está ligado, e o cabo desta rede até ele.",
		"dhcp_rogue":             "Ache o aparelho com esse endereço e MAC (quase sempre um roteador ligado por uma porta LAN) e desligue o DHCP dele.",
		"dns_down":               "Veja se o servidor DNS está rodando e tem internet; enquanto isso, o DHCP pode entregar outro.",
		"dns_slow":               "Veja os servidores para onde ele encaminha e a carga dele.",
		"dns_local":              "Veja se o servidor DNS conhece o domínio local (nomes do DHCP, registros locais).",
		"vlan_unknown":           "Adicione às VLANs da rede no Omini, ou apague do equipamento.",

		// Each insecure service (the alert's key).
		"insecure_service_ftp":           "O FTP manda a senha em texto aberto: desligue no equipamento, ou use SFTP (pelo SSH) ou FTPS no lugar.",
		"insecure_service_telnet":        "O Telnet manda a senha em texto aberto: desligue no equipamento e use SSH no lugar.",
		"insecure_service_http":          "A página de administração só tem HTTP simples: ligue o HTTPS no equipamento e desligue o HTTP ou redirecione-o.",
		"insecure_service_vnc":           "O VNC manda a tela, e muitas vezes uma senha fraca, sem criptografia: use uma senha forte e acesse por SSH ou VPN, ou desligue.",
		"insecure_service_docker":        "Quem alcança esta porta controla o Docker e, com ele, o host inteiro como root: feche a porta 2375 ou proteja a API com TLS (porta 2376, com certificados de cliente); use o socket local ou SSH no lugar.",
		"insecure_service_redis":         "O Redis não pede senha por padrão e qualquer um lê e grava tudo nele: prenda-o ao localhost (ou a uma rede privada do Docker), mantenha o protected mode ligado ou defina requirepass, ou feche a porta.",
		"insecure_service_memcached":     "O Memcached não tem senha: qualquer um lê e altera o que ele guarda. Prenda-o ao localhost (-l 127.0.0.1) ou a uma rede privada do Docker, ou feche a porta.",
		"insecure_service_elasticsearch": "Antes da versão 8, o Elasticsearch não pede senha por padrão: qualquer um lê e apaga os índices. Ligue a segurança dele (xpack.security), prenda-o ao localhost, ou feche a porta.",
		"insecure_service_mongodb":       "O MongoDB muitas vezes roda sem senha em instalações antigas ou em Docker: qualquer um lê e apaga os bancos. Ligue a autorização, prenda-o ao localhost (bindIp), ou feche a porta.",
		"insecure_service_ipmi":          "O IPMI na rede deixa um atacante pegar hashes de senha e, em algumas placas, entrar sem senha: deixe a porta de gerência numa rede só dela, troque a senha padrão e desligue o IPMI pela rede se não usa.",
		"insecure_service_tr069":         "O TR-069 é a gerência remota do roteador pelo seu provedor; aberto na rede local, já foi a porta de entrada de muitos ataques. Desligue o TR-069 (CWMP) do lado da LAN, ou peça ao provedor.",
	},
}

// labels name the parts of a card.
var labels = map[string]map[string]string{
	"en": {
		"critical": "Critical", "warning": "Warning", "info": "Notice", "resolved": "Resolved",
		"type": "Type", "vendor": "Make and model", "os": "System", "ip": "IP address", "mac": "MAC",
		"connected": "Connected to", "offline_since": "Offline since", "tip": "What to do",
		"open": "Open in Omini", "open_map": "Open the map", "example": "example",
	},
	"pt-BR": {
		"critical": "Crítico", "warning": "Aviso", "info": "Informação", "resolved": "Resolvido",
		"type": "Tipo", "vendor": "Marca e modelo", "os": "Sistema", "ip": "Endereço IP", "mac": "MAC",
		"connected": "Conectado a", "offline_since": "Offline desde", "tip": "O que fazer",
		"open": "Abrir no Omini", "open_map": "Abrir o mapa", "example": "exemplo",
	},
}

// facts are a card's details as label/value pairs, in reading order.
func (d *DeviceCard) facts(locale string) [][2]string {
	if d == nil {
		return nil
	}
	l := localeOf(labels, locale)
	var out [][2]string
	add := func(key, v string) {
		if v != "" {
			out = append(out, [2]string{l[key], v})
		}
	}
	kind, maker := d.Type, strings.Join(nonEmpty(d.Vendor, d.Model), " ")
	if kind != "" && d.Model == "" && d.Vendor != "" {
		// A brand alone reads better next to the type: "Switch · Cisco".
		kind, maker = kind+" · "+d.Vendor, ""
	}
	add("type", kind)
	add("vendor", maker)
	add("ip", d.IP)
	add("mac", d.MAC)
	add("connected", d.ConnectedTo)
	add("os", d.OS)
	if d.LastSeen != nil {
		add("offline_since", d.LastSeen.Local().Format("2006-01-02 15:04"))
	}
	return out
}

func nonEmpty(s ...string) []string {
	var out []string
	for _, v := range s {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// movedTips say what to do about a device that answers at another address now
// (DHCP gave it another one): update its integration (the UI's
// "insights.tipMoved", kept in step).
var movedTips = map[string]map[string]string{
	"en": {
		"device_offline":     `DHCP gave it another address: press "Use {moved_to}" on the alert in Omini to update the integration, and give the device a DHCP reservation so it keeps it.`,
		"integration_failed": `DHCP gave the device another address: press "Use {moved_to}" on the alert in Omini to update the integration, and give the device a DHCP reservation so it keeps it.`,
	},
	"pt-BR": {
		"device_offline":     `O DHCP deu outro endereço a ele: clique em "Usar {moved_to}" no alerta no Omini para atualizar a integração, e faça uma reserva de DHCP para que ele o mantenha.`,
		"integration_failed": `O DHCP deu outro endereço ao equipamento: clique em "Usar {moved_to}" no alerta no Omini para atualizar a integração, e faça uma reserva de DHCP para que ele o mantenha.`,
	},
}
