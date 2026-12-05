package switchuitest

// Shapes as the real switch sent them on 2026-11-15; every value is made up
// (addresses, MACs, names, serials and counters).

const statusJSON = `{"hostname":"Core-Switch","description":"Core Switch","model":"Example EX510S-4T2XS","board":"example,ex510s-4t2xs",
"release":{"distribution":"OpenWrt","version":"SNAPSHOT","revision":"r10000-0123456789","description":"OpenWrt SNAPSHOT r10000-0123456789"},
"kernel":"6.18.60","mac":"02:00:00:00:00:aa","uptime":28292,"cpu":23.6,"memory":55.2,
"temperatures":[{"name":"cpu-thermal","celsius":57,"max":null},{"name":"Port 5 module","celsius":43.3,"max":90},
{"name":"Port 1 PHY","celsius":76,"max":null},{"name":"Port 2 PHY","celsius":74,"max":null},
{"name":"Fan controller","celsius":41.5,"max":null,"fan_chip":true},{"name":"Port 5 module PHY","celsius":53.9,"max":60}],
"fans":[{"name":"Fan","rpm":4757}],
"management":{"interface":"lan","device":"switch.20","vlan":20,"mode":"static","ip":"10.20.0.2","prefix":24,"gateway":"10.20.0.1","dns":["10.20.0.1"]},
"time":0}`

const portStats = `{"rx_bytes":140047800456,"tx_bytes":114726295726,"rx_packets":152183044,"tx_packets":99873684,"rx_errors":0,"tx_errors":0,"rx_crc_errors":0,"rx_dropped":0,"tx_dropped":0,"local_dropped":0,"filtered":2,"multicast":299251}`

const portsJSON = `{"ports":[
{"name":"lan1","media":"rj45","enabled":true,"up":true,"speed":10000,"duplex":"full","mtu":1500,"description":"","stats":` + portStats + `},
{"name":"lan2","media":"rj45","enabled":true,"up":true,"speed":10000,"duplex":"full","mtu":1500,"description":"NAS","stats":` + portStats + `},
{"name":"lan3","media":"rj45","enabled":true,"up":true,"speed":10000,"duplex":"full","mtu":1500,"description":"","stats":` + portStats + `},
{"name":"lan4","media":"rj45","enabled":true,"up":true,"speed":1000,"duplex":"full","mtu":1500,"description":"","stats":` + portStats + `},
{"name":"lan5","media":"sfp","enabled":true,"up":true,"speed":10000,"duplex":"full","mtu":1500,"description":"","stats":` + portStats + `},
{"name":"lan6","media":"sfp","enabled":true,"up":true,"speed":10000,"duplex":"full","mtu":1500,"description":"","stats":` + portStats + `}]}`

const devicesJSON = `{"devices":[
{"mac":"02:00:00:00:00:01","vlan":20,"port":"lan3","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:01","vlan":1,"port":"lan3","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:21","vlan":20,"port":"lan1","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:22","vlan":20,"port":"lan3","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:24","vlan":20,"port":"lan1","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:25","vlan":20,"port":"lan1","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:23","vlan":1,"port":"lan3","first":1794156458,"last":1794696209,"gone":true},
{"mac":"02:00:00:00:00:26","vlan":20,"port":"lan2","first":1794156458,"last":1794698751},
{"mac":"02:00:00:00:00:27","vlan":20,"port":"lan3","first":1794156458,"last":1794698751}],
"links":{"lan1":{"up":true,"speed":10000,"since":1794670455},"lan2":{"up":true,"speed":10000,"since":1794670455},
"lan3":{"up":true,"speed":10000,"since":1794670455},"lan4":{"up":true,"speed":1000,"since":1794670455},
"lan5":{"up":true,"speed":10000,"since":1794675621},"lan6":{"up":true,"speed":10000,"since":1794675621}},
"boot":1794670455,
"names":[{"mac":"02:00:00:00:00:01","seen":1794698750,"ip":"10.20.0.1","ipFrom":"arp","arpAt":1794698750,"mdnsHost":"Gateway","mdnsAt":1794646770},
{"mac":"02:00:00:00:00:26","seen":1794698725,"ip":"127.0.0.1","ipFrom":"arp","arpAt":1794698725},
{"mac":"02:00:00:00:00:21","seen":1794698725,"ip":"10.20.0.121","ipFrom":"arp","arpAt":1794698725,"services":["matter"],"mdnsAt":1794698685}],
"listening":["dhcp-requests","dhcp-replies","mdns","arp"],"heard":{"devices":2,"dhcp":210,"arp":155879,"mdns":327814}}`

const lldpJSON = `{"available":true,"neighbors":[{"localPort":"lan3","chassisId":"02:00:00:00:00:b0","name":"Example-Aggregation","description":"EXAMPLE-AGG8","portId":"Port 2","portDescription":"Port 2","ttl":120}]}`

const vlansJSON = `{"bridge":"switch","vlans":[{"id":1,"name":"Admin","section":"vlan1","local":false},{"id":20,"name":"LAN-20","section":"vlan20","local":true}],
"ports":{"lan1":[{"id":20,"tagged":false,"pvid":true}],"lan2":[{"id":20,"tagged":false,"pvid":true}],
"lan3":[{"id":1,"tagged":true,"pvid":false},{"id":20,"tagged":false,"pvid":true}],"lan4":[{"id":20,"tagged":false,"pvid":true}],
"lan5":[{"id":20,"tagged":false,"pvid":true}],"lan6":[{"id":20,"tagged":false,"pvid":true}]}}`

const stpJSON = `{"bridge":"switch","enabled":false,"bridgeId":"7000.0200000000aa","rootId":"7000.0200000000aa","rootPort":0,"rootCost":0,"topologyChanges":0,
"priority":28672,"forwardDelay":8,"helloTime":1,"maxAge":10,"ageingTime":300,"snooping":false,"querier":false,"queryInterval":125,"mtu":1500,
"ports":[{"port":"lan1","state":"forwarding","cost":2,"designatedRoot":"7000.0200000000aa","designatedBridge":"7000.0200000000aa"},
{"port":"lan2","state":"forwarding","cost":2,"designatedRoot":"7000.0200000000aa","designatedBridge":"7000.0200000000aa"},
{"port":"lan3","state":"forwarding","cost":2,"designatedRoot":"7000.0200000000aa","designatedBridge":"7000.0200000000aa"},
{"port":"lan4","state":"forwarding","cost":5,"designatedRoot":"7000.0200000000aa","designatedBridge":"7000.0200000000aa"},
{"port":"lan5","state":"forwarding","cost":2,"designatedRoot":"7000.0200000000aa","designatedBridge":"7000.0200000000aa"},
{"port":"lan6","state":"forwarding","cost":2,"designatedRoot":"7000.0200000000aa","designatedBridge":"7000.0200000000aa"}]}`

const fanJSON = `{"present":true,"config":{"mode":"full","profile":"balanced","fixed":20,"pwm":1,"freq":22500},
"state":{"at":1794698774,"chip":"adt7476","mode":"full","profile":"balanced","pwm":1,"duty":100,"wanted":100,"by":null,"celsius":null,"limit":null,"reason":null,"fans":[{"n":1,"rpm":4720}],"ok":true,"frequency":22500},
"profiles":{"quiet":{"window":20,"min":25},"balanced":{"window":25,"min":30},"cool":{"window":30,"min":40}}}`

const opticsJSON = `{"modules":[{"port":"lan5","present":true,"identifier":"","vendor":"","part":"","serial":"","connector":"","wavelength":"","temperature":"","voltage":"","bias":"","txPower":"","rxPower":""},
{"port":"lan6","present":true,"identifier":"","vendor":"","part":"","serial":"","connector":"","wavelength":"","temperature":"","voltage":"","bias":"","txPower":"","rxPower":""}]}`

const healthJSON = `{"health":{"at":1794698372,"items":[{"id":"keep","title":"Kept by updates","state":"ok","detail":"This app and its data stay when the firmware is updated."},
{"id":"backup","title":"Backups to Git","state":"problem","detail":"The last backup failed."}]},
"repairs":[{"at":1794330164,"what":"Marked the switch as set up"}],"running":null}`

const historyListJSON = `{"versions":[{"id":1,"t":1794331967,"source":"start","what":null,"changes":[]},
{"id":2,"t":1794562336,"source":"app","what":"HTTPS on","changes":[{"file":"uhttpd","section":"main","type":"uhttpd","kind":"changed","option":"listen_https","from":null,"to":"0.0.0.0:443 [::]:443","vlan":null}]}],"keep":50}`
