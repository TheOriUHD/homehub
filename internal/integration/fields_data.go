package integration

// typeFields is the add/edit form of every integration type (see fields.go).
// Keys are exactly what the web editor (web/src/pages/systems/editor.tsx)
// puts into config and secrets; labels and hints are its EN/DE strings.
var typeFields = map[string][]Field{
	"proxmox": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "pve.lan",
			Label: "Host", LabelDe: "Host",
			Hint:   "Hostname or IP (port 8006), or a full URL like https://pve.lan:8006",
			HintDe: "Hostname oder IP (Port 8006) oder eine URL wie https://pve.lan:8006",
		},
		{
			Key: "tokenId", Kind: "text", Required: true, Placeholder: "root@pam!homehub",
			Label: "API token id", LabelDe: "API-Token-ID",
			Hint:   "Datacenter → Permissions → API Tokens. Disable privilege separation or grant PVEAuditor + PVEVMAdmin.",
			HintDe: "Datacenter → Permissions → API Tokens. Privilege Separation abwählen oder PVEAuditor + PVEVMAdmin geben.",
		},
		{
			Key: "tokenSecret", Kind: "password", Secret: true, Required: true,
			Label: "API token secret", LabelDe: "API-Token-Secret",
			Hint:   "Shown once by Proxmox when the token is created",
			HintDe: "Wird von Proxmox nur einmal beim Erstellen des Tokens angezeigt",
		},
		{
			Key: "fingerprint", Kind: "text", Placeholder: "AA:BB:CC:…",
			Label: "Certificate fingerprint", LabelDe: "Zertifikat-Fingerprint",
			Hint:   "SHA-256 from the node's Certificates page. Safer than skipping verification.",
			HintDe: "SHA-256 von der Zertifikatseite des Nodes. Sicherer, als die Prüfung zu überspringen.",
		},
		{
			Key: "insecureTls", Kind: "bool", Default: false,
			Label: "Skip TLS verification", LabelDe: "TLS-Prüfung überspringen",
			Hint:   "Accept any certificate. Prefer pinning the fingerprint below.",
			HintDe: "Akzeptiert jedes Zertifikat. Besser: unten den Fingerprint pinnen.",
		},
	},

	"docker": {
		{
			Key: "transport", Kind: "select", Required: true, Default: "socket",
			Label: "Connection", LabelDe: "Verbindung",
			Options: []FieldOption{
				{Value: "socket", Label: "Local socket", LabelDe: "Lokaler Socket"},
				{Value: "tcp", Label: "TCP", LabelDe: "TCP"},
				{Value: "ssh", Label: "SSH", LabelDe: "SSH"},
			},
		},
		{
			Key: "socketPath", Kind: "text", Default: "/var/run/docker.sock", Placeholder: "/var/run/docker.sock",
			Label: "Socket path", LabelDe: "Socket-Pfad",
			Hint:   "Docker socket on the HomeHub machine. In a container, mount it in first.",
			HintDe: "Docker-Socket auf der HomeHub-Maschine. Im Container erst hineinmounten.",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"socket"}}},
		},
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "192.168.1.20",
			Label: "Host", LabelDe: "Host",
			Hint:   "Hostname or IP. Port 2376 with TLS, 2375 without. Append :port to override.",
			HintDe: "Hostname oder IP. Port 2376 mit TLS, 2375 ohne. Mit :port überschreiben.",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"tcp"}}},
		},
		{
			Key: "tls", Kind: "bool", Default: false,
			Label: "Use TLS (recommended for TCP)", LabelDe: "TLS verwenden (empfohlen für TCP)",
			Hint:   "Mutual TLS from Docker's certificate guide. Paste the PEM files below.",
			HintDe: "Mutual TLS nach Dockers Zertifikats-Anleitung. Füge unten die PEM-Dateien ein.",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"tcp"}}},
		},
		{
			Key: "caCert", Kind: "textarea", Secret: true, Placeholder: "-----BEGIN CERTIFICATE-----",
			Label: "CA certificate (PEM)", LabelDe: "CA-Zertifikat (PEM)",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"tcp"}}, {Key: "tls", Equals: []any{true}}},
		},
		{
			Key: "clientCert", Kind: "textarea", Secret: true, Placeholder: "-----BEGIN CERTIFICATE-----",
			Label: "Client certificate (PEM)", LabelDe: "Client-Zertifikat (PEM)",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"tcp"}}, {Key: "tls", Equals: []any{true}}},
		},
		{
			Key: "clientKey", Kind: "textarea", Secret: true, Placeholder: "-----BEGIN PRIVATE KEY-----",
			Label: "Client key (PEM)", LabelDe: "Client-Schlüssel (PEM)",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"tcp"}}, {Key: "tls", Equals: []any{true}}},
		},
		{
			Key: SSHHostIDKey, Kind: "sshHost",
			Label: "SSH host", LabelDe: "SSH-Host",
			Hint:   "Pick a saved host, or enter credentials just for this system.",
			HintDe: "Wähle einen gespeicherten Host oder gib Zugangsdaten nur für dieses System ein.",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}},
		},
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "192.168.1.20",
			Label: "Host", LabelDe: "Host",
			Hint:   "Hostname or IP of the Docker machine.",
			HintDe: "Hostname oder IP der Docker-Maschine.",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}, unbound()},
		},
		{
			Key: "port", Kind: "number", Default: 22, Min: num(1), Max: num(65535),
			Label: "Port", LabelDe: "Port",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}, unbound()},
		},
		{
			Key: "username", Kind: "text", Required: true, Placeholder: "root",
			Label: "Username", LabelDe: "Benutzername",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}, unbound()},
		},
		{
			Key: "authType", Kind: "select", Default: "password",
			Label: "Authentication", LabelDe: "Authentifizierung",
			Options: []FieldOption{
				{Value: "password", Label: "Password", LabelDe: "Passwort"},
				{Value: "key", Label: "Private key", LabelDe: "Privater Schlüssel"},
			},
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}, unbound()},
		},
		{
			Key: "sshSecret", Kind: "password", Secret: true, Required: true,
			Label: "SSH password", LabelDe: "SSH-Passwort",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}, unbound(), {Key: "authType", Equals: []any{"password", nil}}},
		},
		{
			Key: "sshSecret", Kind: "textarea", Secret: true, Required: true, Placeholder: "-----BEGIN OPENSSH PRIVATE KEY-----",
			Label: "Private key (PEM)", LabelDe: "Privater Schlüssel (PEM)",
			ShowIf: []FieldCondition{{Key: "transport", Equals: []any{"ssh"}}, unbound(), {Key: "authType", Equals: []any{"key"}}},
		},
	},

	"pihole": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "pihole.lan",
			Label: "Host", LabelDe: "Host",
			Hint:   "Web interface, e.g. pihole.lan or http://192.168.1.5:8080",
			HintDe: "Weboberfläche, z. B. pihole.lan oder http://192.168.1.5:8080",
		},
		{
			Key: "password", Kind: "password", Secret: true, Required: true,
			Label: "Password", LabelDe: "Passwort",
			Hint:   "v6 app password (Settings → Web Interface / API) or v5 API token (Settings → API)",
			HintDe: "v6-App-Passwort (Settings → Web Interface / API) oder v5-API-Token (Settings → API)",
		},
		skipTLS(),
	},

	"adguard": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "192.168.1.5:3000",
			Label: "Host", LabelDe: "Host",
			Hint:   "Web interface, default port 3000, e.g. 192.168.1.5:3000",
			HintDe: "Weboberfläche, Standardport 3000, z. B. 192.168.1.5:3000",
		},
		{
			// Stored in the vault, but shown in clear like the editor does.
			Key: "username", Kind: "text", Secret: true, Required: true,
			Label: "Username", LabelDe: "Benutzername",
		},
		{
			Key: "password", Kind: "password", Secret: true, Required: true,
			Label: "Password", LabelDe: "Passwort",
		},
		skipTLS(),
	},

	"homeassistant": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "homeassistant.lan:8123",
			Label: "Host", LabelDe: "Host",
			Hint:   "Hostname or IP (port 8123), e.g. homeassistant.lan:8123",
			HintDe: "Hostname oder IP (Port 8123), z. B. homeassistant.lan:8123",
		},
		{
			Key: "token", Kind: "password", Secret: true, Required: true,
			Label: "Long-lived access token", LabelDe: "Langlebiger Zugriffstoken",
			Hint:   "Home Assistant profile → Security → Long-lived access tokens",
			HintDe: "Home-Assistant-Profil → Sicherheit → Langlebige Zugangstoken",
		},
		skipTLS(),
	},

	// Package dbsql registers as "mysql".
	"mysql": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "db.lan:3306",
			Label: "Host", LabelDe: "Host",
			Hint:   "Address and port, default 3306",
			HintDe: "Adresse und Port, Standard 3306",
		},
		{
			Key: "username", Kind: "text", Secret: true, Required: true,
			Label: "Username", LabelDe: "Benutzername",
			Hint:   "Monitoring needs PROCESS and SELECT. Full features need broader rights.",
			HintDe: "Monitoring braucht PROCESS und SELECT, der volle Umfang mehr Rechte.",
		},
		{
			Key: "password", Kind: "password", Secret: true,
			Label: "Password", LabelDe: "Passwort",
		},
		{
			Key: "tls", Kind: "bool", Default: false,
			Label: "Use TLS", LabelDe: "TLS verwenden",
			Hint:   "Encrypt the connection to the server",
			HintDe: "Verschlüsselt die Verbindung zum Server",
		},
		skipTLSIf("tls"),
	},

	"mongodb": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "mongo.lan:27017",
			Label: "Host", LabelDe: "Host",
			Hint:   "Address and port, default 27017",
			HintDe: "Adresse und Port, Standard 27017",
		},
		{
			Key: "username", Kind: "text", Secret: true, Required: true,
			Label: "Username", LabelDe: "Benutzername",
			Hint:   "Leave empty only if the server allows anonymous access",
			HintDe: "Nur leer lassen, wenn der Server anonymen Zugriff erlaubt",
		},
		{
			Key: "password", Kind: "password", Secret: true,
			Label: "Password", LabelDe: "Passwort",
		},
		{
			Key: "authSource", Kind: "text", Placeholder: "admin",
			Label: "Auth database", LabelDe: "Auth-Datenbank",
			Hint:   "Where the user is defined, default admin",
			HintDe: "Wo der Benutzer definiert ist, Standard admin",
		},
		{
			Key: "tls", Kind: "bool", Default: false,
			Label: "Use TLS", LabelDe: "TLS verwenden",
			Hint:   "Encrypt the connection to the server",
			HintDe: "Verschlüsselt die Verbindung zum Server",
		},
		skipTLSIf("tls"),
	},

	"truenas": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "truenas.lan",
			Label: "Host", LabelDe: "Host",
			Hint:   "The TrueNAS web address, e.g. truenas.lan or https://192.168.1.8",
			HintDe: "Die TrueNAS-Webadresse, z. B. truenas.lan oder https://192.168.1.8",
		},
		{
			Key: "apiKey", Kind: "password", Secret: true, Required: true,
			Label: "API key", LabelDe: "API-Schlüssel",
			Hint:   "Create one in TrueNAS under Credentials → API Keys",
			HintDe: "In TrueNAS unter Credentials → API Keys anlegen",
		},
		{
			Key: "username", Kind: "text",
			Label: "NAS username (recommended on 25.x)", LabelDe: "NAS-Benutzername (empfohlen ab 25.x)",
			Hint:   "Owner of the API key. Enables the WebSocket API instead of the deprecated REST API.",
			HintDe: "Besitzer des API-Schlüssels. Aktiviert die WebSocket-API statt der veralteten REST-API.",
		},
		{
			Key: "insecureTls", Kind: "bool", Default: false,
			Label: "Skip TLS verification", LabelDe: "TLS-Prüfung überspringen",
			Hint:   "Needed for the self-signed certificate TrueNAS ships with",
			HintDe: "Nötig für das selbstsignierte Zertifikat, mit dem TrueNAS ausgeliefert wird",
		},
	},

	"amp": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "amp.lan:8080",
			Label: "Panel address", LabelDe: "Panel-Adresse",
			Hint:   "ADS controller host and port, e.g. amp.lan:8080 or https://panel.example.com",
			HintDe: "Host und Port des ADS-Controllers, z. B. amp.lan:8080 oder https://panel.example.com",
		},
		{
			// Config, not a secret: AMP keeps the username in plain config.
			Key: "username", Kind: "text", Required: true,
			Label: "Username", LabelDe: "Benutzername",
			Hint:   "A dedicated AMP user. HomeHub gets exactly its permissions.",
			HintDe: "Ein eigener AMP-Benutzer. HomeHub bekommt genau dessen Berechtigungen.",
		},
		{
			Key: "password", Kind: "password", Secret: true, Required: true,
			Label: "Password", LabelDe: "Passwort",
		},
		{
			Key: "insecureTls", Kind: "bool", Default: false,
			Label: "Skip TLS verification", LabelDe: "TLS-Prüfung überspringen",
			Hint:   "Allow a self-signed certificate on the panel.",
			HintDe: "Erlaubt ein selbstsigniertes Zertifikat auf dem Panel.",
		},
	},

	"tailscale": {
		{
			Key: "tailnet", Kind: "text", Placeholder: "example.com",
			Label: "Tailnet", LabelDe: "Tailnet",
			Hint:   "Tailnet name from the admin console. Empty uses the token's default.",
			HintDe: "Tailnet-Name aus der Admin-Konsole. Leer nutzt den Standard des Tokens.",
		},
		{
			Key: "apiKey", Kind: "password", Secret: true, Required: true,
			Label: "API access token", LabelDe: "API-Zugriffstoken",
			Hint:   "Tailscale admin console → Settings → Keys (starts with tskey-api-)",
			HintDe: "Tailscale-Admin-Konsole → Settings → Keys (beginnt mit tskey-api-)",
		},
		{
			Key: "autoRenewKey", Kind: "bool", Default: false,
			Label: "Renew the API token automatically", LabelDe: "API-Token automatisch erneuern",
			Hint:   "One day before expiry HomeHub creates a new token and revokes the old one.",
			HintDe: "Einen Tag vor Ablauf erstellt HomeHub einen neuen Token und widerruft den alten.",
		},
	},

	// Caddy is created through POST /caddy/pair (name, baseUrl, code), see
	// CreateVia; its secrets come from pairing and the Cloudflare link.
	"caddy": {
		{
			Key: "baseUrl", Kind: "text", Required: true, Placeholder: "10.0.0.2:9776",
			Label: "Helper address", LabelDe: "Helper-Adresse",
			Hint:   "Where caddy-reader listens on the Caddy host, e.g. 10.0.0.2:9776",
			HintDe: "Wo caddy-reader auf dem Caddy-Host lauscht, z. B. 10.0.0.2:9776",
		},
	},

	"aperture": {
		{
			Key: "baseUrl", Kind: "url", Required: true, Placeholder: "https://aperture.example.com",
			Label: "Aperture address", LabelDe: "Aperture-Adresse",
			Hint:   "The address your browser also reaches, e.g. https://aperture.example.com",
			HintDe: "Die Adresse, die auch dein Browser erreicht, z. B. https://aperture.example.com",
		},
		{
			Key: "apiKey", Kind: "password", Secret: true, Required: true,
			Label: "API token", LabelDe: "API-Token",
			Hint:   "Admin token from Settings → Integrations → API tokens. Scopes: media:live, system:read, storage:read, cameras:read.",
			HintDe: "Admin-Token aus Settings → Integrations → API tokens. Scopes: media:live, system:read, storage:read, cameras:read.",
		},
	},

	"moonraker": {
		{
			Key: "baseUrl", Kind: "url", Required: true, Placeholder: "http://printer.local:7125",
			Label: "Moonraker address", LabelDe: "Moonraker-Adresse",
			Hint:   "Moonraker URL, e.g. http://printer.local:7125, or your Fluidd or Mainsail address",
			HintDe: "Moonraker-URL, z. B. http://printer.local:7125, oder deine Fluidd- oder Mainsail-Adresse",
		},
		{
			Key: "apiKey", Kind: "password", Secret: true,
			Label: "API key (optional)", LabelDe: "API-Schlüssel (optional)",
			Hint:   "Only if Moonraker requires authentication. Most LAN setups need none.",
			HintDe: "Nur falls Moonraker Authentifizierung verlangt. Die meisten LAN-Setups brauchen keine.",
		},
	},

	"pbs": {
		monitorAddress("https://192.168.1.10:8007", "Port 8007, https by default", "Port 8007, standardmäßig https"),
		{
			Key: "tokenId", Kind: "text", Required: true, Placeholder: "homehub@pbs!read",
			Label: "Token ID", LabelDe: "Token-ID",
			Hint:   "Created under Access Control, API Token",
			HintDe: "Wird unter Access Control, API Token erstellt",
		},
		{
			Key: "token_secret", Kind: "password", Secret: true, Required: true,
			Label: "Token secret", LabelDe: "Token-Secret",
			Hint:   "Needs Datastore.Audit and Sys.Audit",
			HintDe: "Braucht Datastore.Audit und Sys.Audit",
		},
		skipTLS(),
	},

	"postgresql": {
		{
			Key: "host", Kind: "text", Required: true, Placeholder: "192.168.1.22",
			Label: "Host", LabelDe: "Host",
		},
		{
			// A string on purpose: the driver reads the port as text.
			Key: "port", Kind: "text", Placeholder: "5432",
			Label: "Port", LabelDe: "Port",
		},
		{
			Key: "database", Kind: "text", Placeholder: "postgres",
			Label: "Default database", LabelDe: "Standarddatenbank",
			Hint:   "Used to read the server, postgres by default",
			HintDe: "Zum Auslesen des Servers, standardmäßig postgres",
		},
		{
			Key: "tlsMode", Kind: "select", Default: "prefer",
			Label: "TLS mode", LabelDe: "TLS-Modus",
			Hint:   "prefer uses TLS when the server offers it",
			HintDe: "prefer nutzt TLS, wenn der Server es anbietet",
			Options: []FieldOption{
				{Value: "prefer", Label: "prefer", LabelDe: "prefer"},
				{Value: "require", Label: "require", LabelDe: "require"},
				{Value: "verify-ca", Label: "verify-ca", LabelDe: "verify-ca"},
				{Value: "verify-full", Label: "verify-full", LabelDe: "verify-full"},
				{Value: "disable", Label: "disable", LabelDe: "disable"},
			},
		},
		{
			Key: "username", Kind: "text", Secret: true, Required: true,
			Label: "Username", LabelDe: "Benutzername",
			Hint:   "A role with pg_monitor is enough",
			HintDe: "Eine Rolle mit pg_monitor genügt",
		},
		{
			Key: "password", Kind: "password", Secret: true, Required: true,
			Label: "Password", LabelDe: "Passwort",
		},
	},

	"unraid": {
		monitorAddress("http://192.168.1.5", "The web interface address", "Die Adresse der Weboberfläche"),
		{
			Key: "api_key", Kind: "password", Secret: true, Required: true,
			Label: "API key", LabelDe: "API-Schlüssel",
			Hint:   "Create a key with the viewer role",
			HintDe: "Einen Schlüssel mit der Rolle viewer erstellen",
		},
		skipTLS(),
	},

	"forgejo": {
		monitorAddress("https://git.example.com", "", ""),
		{
			Key: "token", Kind: "password", Secret: true, Required: true,
			Label: "Token", LabelDe: "Token",
			Hint:   "read:repository is enough",
			HintDe: "read:repository genügt",
		},
		skipTLS(),
	},

	"prometheus": {
		monitorAddress("http://192.168.1.28:9090", "", ""),
		{
			Key: "alertmanagerAddress", Kind: "url", Placeholder: "http://192.168.1.28:9093",
			Label: "Alertmanager address", LabelDe: "Alertmanager-Adresse",
			Hint:   "Without it, alerts come from Prometheus rules",
			HintDe: "Ohne sie kommen Alerts aus den Prometheus-Regeln",
		},
	},

	"grafana": {
		monitorAddress("https://grafana.example.com", "", ""),
		{
			Key: "token", Kind: "password", Secret: true, Required: true,
			Label: "Token", LabelDe: "Token",
			Hint:   "A service account token with the Viewer role",
			HintDe: "Ein Service-Account-Token mit der Rolle Viewer",
		},
		skipTLS(),
	},

	"uptimekuma": {
		monitorAddress("http://192.168.1.70:3001", "", ""),
		{
			Key: "slug", Kind: "text", Required: true, Placeholder: "homelab",
			Label: "Status page slug", LabelDe: "Slug der Statusseite",
			Hint:   "The last part of the status page address",
			HintDe: "Der letzte Teil der Adresse der Statusseite",
		},
	},

	"ntfy": {
		monitorAddress("https://ntfy.example.com", "", ""),
	},

	"pocketid": {
		monitorAddress("https://id.example.com",
			"No API key: Pocket ID keys are full admin keys",
			"Kein API-Schlüssel: Pocket-ID-Schlüssel sind volle Admin-Schlüssel"),
		{
			Key: "gateAddress", Kind: "url", Placeholder: "https://auth.example.com",
			Label: "Gate address", LabelDe: "Gate-Adresse",
			Hint:   "TinyAuth in front of your services",
			HintDe: "TinyAuth vor deinen Diensten",
		},
	},

	"cloudflared": {
		monitorAddress("http://192.168.1.27:2000",
			"The connector's metrics port. Add one system per connector",
			"Der Metrics-Port des Connectors. Pro Connector ein System anlegen"),
	},

	"switchui": {
		{
			// Empty means the driver's default, http://192.168.1.2.
			Key: "baseUrl", Kind: "url", Placeholder: "http://192.168.1.2",
			Label: "Address", LabelDe: "Adresse",
			Hint:   "The switch's management address. Leave empty for http://192.168.1.2",
			HintDe: "Die Verwaltungsadresse des Switches. Leer lassen für http://192.168.1.2",
		},
		{
			Key: "apiKey", Kind: "password", Secret: true, Required: true,
			Label: "API key", LabelDe: "API-Schlüssel",
			Hint:   "Create a key named “HomeHub” under Settings, Management, API keys: read-only to watch, admin to change ports",
			HintDe: "Schlüssel „HomeHub“ unter Einstellungen, Verwaltung, API-Schlüssel anlegen: Nur-Lesen zum Ansehen, Admin für Änderungen",
		},
	},

	// A network is created with only optional SSH access; its servers pair
	// afterwards, one 6-digit code each, from the network's setup page.
	"minecraft": {
		{
			Key: SSHHostIDKey, Kind: "sshHost",
			Label: "SSH host", LabelDe: "SSH-Host",
			Hint:   "Pick a saved host, or enter credentials just for this network.",
			HintDe: "Wähle einen gespeicherten Host oder gib Zugangsdaten nur für dieses Netzwerk ein.",
		},
		{
			Key: "sshHost", Kind: "text", Placeholder: "192.168.1.10",
			Label: "SSH host", LabelDe: "SSH-Host",
			Hint:   "Optional. The machine running this network, for full restarts.",
			HintDe: "Optional. Die Maschine dieses Netzwerks, für vollständige Neustarts.",
			ShowIf: []FieldCondition{unbound()},
		},
		{
			Key: "sshPort", Kind: "number", Default: 22, Min: num(1), Max: num(65535),
			Label: "SSH port", LabelDe: "SSH-Port",
			ShowIf: []FieldCondition{unbound()},
		},
		{
			Key: "sshUser", Kind: "text", Placeholder: "minecraft",
			Label: "SSH user", LabelDe: "SSH-Benutzer",
			ShowIf: []FieldCondition{unbound()},
		},
		{
			Key: "sshPassword", Kind: "password", Secret: true,
			Label: "SSH password", LabelDe: "SSH-Passwort",
			Hint:   "Password or key, one is enough. Stored encrypted, never shown again.",
			HintDe: "Passwort oder Schlüssel, eins reicht. Verschlüsselt gespeichert, nie wieder angezeigt.",
			ShowIf: []FieldCondition{unbound()},
		},
		{
			Key: "sshKey", Kind: "textarea", Secret: true, Placeholder: "-----BEGIN OPENSSH PRIVATE KEY-----",
			Label: "SSH private key", LabelDe: "Privater SSH-Schlüssel",
			Hint:   "PEM/OpenSSH format. Preferred over a password.",
			HintDe: "PEM/OpenSSH-Format. Einem Passwort vorzuziehen.",
			ShowIf: []FieldCondition{unbound()},
		},
	},

	// A fleet takes nothing but its name; hosts are onboarded over SSH
	// afterwards, from the fleet's page.
	"patchpilot": {},
}

// skipTLS is the editor's shared "Skip TLS verification" checkbox.
func skipTLS() Field {
	return Field{
		Key: "insecureTls", Kind: "bool", Default: false,
		Label: "Skip TLS verification", LabelDe: "TLS-Prüfung überspringen",
		Hint:   "Accept any certificate when connecting over HTTPS.",
		HintDe: "Akzeptiert bei HTTPS-Verbindungen jedes Zertifikat.",
	}
}

// skipTLSIf is skipTLS shown only while the bool field key is on.
func skipTLSIf(key string) Field {
	f := skipTLS()
	f.ShowIf = []FieldCondition{{Key: key, Equals: []any{true}}}
	return f
}

// monitorAddress is the required address field of the read-only monitors.
func monitorAddress(placeholder, hint, hintDe string) Field {
	return Field{
		Key: "address", Kind: "url", Required: true, Placeholder: placeholder,
		Label: "Address", LabelDe: "Adresse",
		Hint: hint, HintDe: hintDe,
	}
}

// unbound shows the inline SSH fields only while no registry host is picked.
func unbound() FieldCondition {
	return FieldCondition{Key: SSHHostIDKey, Equals: []any{"", nil}}
}
