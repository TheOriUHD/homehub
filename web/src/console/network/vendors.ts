// Turning MAC addresses into something a person recognises. Ported as is from
// the switch UI (src/lib/vendors.ts); categoryFromVendor returns null on no
// match, so the caller's private-address fallback still runs.

const SUFFIXES =
  /[,.]?\s*\b(incorporated|inc|corporation|corp|co|ltd|limited|llc|gmbh|ag|sa|s\.a|bv|b\.v|oy|ab|plc|pte|pty|kg|srl|s\.r\.l|technologies|technology|electronics|international|trading|holdings|group|company)\b\.?/gi;

/** "Brother Industries, Ltd." -> "Brother", "HUAWEI TECHNOLOGIES CO.,LTD" -> "Huawei". */
export function shortVendor(org: string): string {
  const special: [RegExp, string][] = [
    [/proxmox/i, "Proxmox"],
    [/raspberry pi/i, "Raspberry Pi"],
    [/ubiquiti/i, "Ubiquiti"],
    [/hewlett packard enterprise/i, "HPE"],
    [/hewlett|^hp inc/i, "HP"],
    [/amazon/i, "Amazon"],
    [/apple/i, "Apple"],
    [/samsung/i, "Samsung"],
    [/espressif/i, "Espressif"],
    [/gl technologies/i, "GL.iNet"],
    [/grandstream/i, "Grandstream"],
    [/sony interactive/i, "PlayStation"],
    [/nintendo/i, "Nintendo"],
    [/signify|philips lighting/i, "Philips Hue"],
    [/vmware/i, "VMware"],
    [/intel corporate/i, "Intel"],
    [/micro-star/i, "MSI"],
    [/asustek/i, "ASUS"],
    [/giga-byte/i, "Gigabyte"],
    [/tp-link/i, "TP-Link"],
    [/avm/i, "AVM"],
  ];
  for (const [pattern, name] of special) if (pattern.test(org)) return name;
  let name = org
    .replace(SUFFIXES, "")
    .replace(/[,.\s]+$/, "")
    .replace(/\s{2,}/g, " ")
    .trim();
  name = name.split(/\s+/).slice(0, 2).join(" ");
  if (name === name.toUpperCase() && name.length > 4) {
    name = name.charAt(0) + name.slice(1).toLowerCase();
  }
  return name || org;
}

export type Category =
  | "switch"
  | "ap"
  | "gateway"
  | "server"
  | "vm"
  | "computer"
  | "phone"
  | "tv"
  | "printer"
  | "storage"
  | "iot"
  | "speaker"
  | "camera"
  | "console"
  | "board"
  | "kvm"
  | "voip"
  | "unknown";

const VENDOR_CATEGORIES: [RegExp, Category][] = [
  [/proxmox|vmware|qemu|xensource|parallels/i, "vm"],
  [/raspberry/i, "board"],
  [/brother|canon|epson|lexmark|kyocera|xerox|^hp$/i, "printer"],
  [/synology|qnap|western digital|seagate|asustor/i, "storage"],
  [/amazon|roku|lg electronics|vizio|tcl|hisense|chromecast/i, "tv"],
  [/sonos|bose|denon|yamaha/i, "speaker"],
  [/hikvision|dahua|reolink|axis comm|amcrest/i, "camera"],
  [/nintendo|playstation|valve/i, "console"],
  [
    /espressif|tuya|shelly|philips hue|wiz|ikea|xiaomi|aqara|sonoff|itead/i,
    "iot",
  ],
  [/grandstream|gigaset|yealink|polycom|snom|cisco spa/i, "voip"],
  [/gl\.inet/i, "kvm"],
  [/hpe|supermicro|dell|lenovo|fujitsu/i, "server"],
  [/intel|realtek|asus|msi|gigabyte|asrock|micro-star/i, "computer"],
  [/apple|samsung|google|oneplus|motorola|huawei|oppo|vivo/i, "phone"],
  [/ubiquiti|tp-link|netgear|mikrotik|aruba|zyxel|avm/i, "switch"],
];

export function categoryFromVendor(vendor: string): Category | null {
  for (const [pattern, category] of VENDOR_CATEGORIES)
    if (pattern.test(vendor)) return category;
  return null;
}

export function categoryFromName(name: string): Category | null {
  const n = name.toLowerCase();
  if (/\busw\b|switch|flex/.test(n)) return "switch";
  if (/\bu\d|\bu6|\bu7|\buap|access point|\bac lr|\bap\b/.test(n)) return "ap";
  if (/gateway|\bucg|\budm|router|\buxg/.test(n)) return "gateway";
  if (/printer/.test(n)) return "printer";
  if (/\btv\b|fire tv|apple tv|chromecast|shield/.test(n)) return "tv";
  if (/iphone|android|pixel|galaxy|phone/.test(n)) return "phone";
  if (/macbook|laptop|thinkpad|desktop|\bpc\b|imac|mac mini/.test(n))
    return "computer";
  if (/\bnas\b|synology|truenas|unraid/.test(n)) return "storage";
  if (/proxmox|\bpve\b|esxi|server|ilo|idrac/.test(n)) return "server";
  if (/kvm/.test(n)) return "kvm";
  if (/camera|cam\b|doorbell/.test(n)) return "camera";
  return null;
}

/** A category from what a device announced: mDNS services, model and DHCP client type. */
export function categoryFromAnnounced(a: {
  services?: string[];
  model?: string;
  vendorClass?: string;
}): Category | null {
  const services = new Set(a.services ?? []);
  const model = (a.model ?? "").toLowerCase();
  if (/^macbook|^imac|^macmini|^mac\d|^macpro|^macstudio/.test(model))
    return "computer";
  if (/^iphone|^ipad|^watch/.test(model)) return "phone";
  if (/^appletv/.test(model)) return "tv";
  if (
    /^audioaccessory|homepod|nest mini|home mini|nest audio|nest hub/.test(
      model,
    )
  )
    return "speaker";
  if (
    services.has("ipp") ||
    services.has("ipps") ||
    services.has("printer") ||
    services.has("pdl-datastream")
  )
    return "printer";
  if (services.has("googlecast")) return "tv";
  // Not spotify-connect: computers running the Spotify app announce it too.
  if (services.has("raop") || services.has("sonos")) return "speaker";
  if (services.has("home-assistant")) return "server";
  if (services.has("airplay")) return "tv";
  if (services.has("hap")) return "iot";
  if (services.has("companion-link") || services.has("workstation"))
    return "computer";
  const vc = (a.vendorClass ?? "").toLowerCase();
  if (vc.startsWith("android-dhcp")) return "phone";
  if (vc.startsWith("msft")) return "computer";
  if (vc.startsWith("udhcp")) return "iot";
  return categoryFromName(model);
}

/** Last two bytes, as UniFi labels unnamed devices: "Brother b0:73". */
export function macTail(mac: string): string {
  return mac.slice(-5);
}
