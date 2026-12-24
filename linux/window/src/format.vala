// Numbers, times and places written for people, as the other apps write them.
namespace Flint.Fmt {
    /// A number of bytes, counted in thousands as speeds and plans are.
    public string amount (int64 bytes) {
        if (bytes < 1000) {
            return L.n ("%d bytes", bytes);
        }
        double v = bytes / 1000.0;
        if (v < 1000) {
            return number (v, 0) + " " + L.t ("KB");
        }
        v /= 1000;
        if (v < 1000) {
            return number (v, 1) + " " + L.t ("MB");
        }
        v /= 1000;
        if (v < 1000) {
            return number (v, 2) + " " + L.t ("GB");
        }
        return number (v / 1000, 2) + " " + L.t ("TB");
    }

    /// A number with at most digits after the point, written with the
    /// separator of the language shown.
    string number (double v, int digits) {
        var text = "%.*f".printf (digits, v);
        if (digits > 0 && "." in text) {
            while (text.has_suffix ("0")) {
                text = text.substring (0, text.length - 1);
            }
            if (text.has_suffix (".")) {
                text = text.substring (0, text.length - 1);
            }
        }
        return L.current () == "ru" ? text.replace (".", ",") : text;
    }

    public string rate (int64 bytes) {
        return L.f ("%@/s", amount (bytes));
    }

    /// A moment from the agent, or null for a time no calendar holds: a
    /// provider may send any number.
    public DateTime? local (int64 seconds) {
        if (seconds <= 0 || seconds > 253402300799 - 86400) {
            return null;
        }
        return new DateTime.from_unix_local (seconds);
    }

    // Dates are in the language the app shows, not in the system's: the
    // names strftime gives follow the system locale.
    const string[] MONTHS_EN = { "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec" };
    const string[] MONTHS_RU = { "янв.", "февр.", "мар.", "апр.", "мая", "июн.", "июл.", "авг.", "сент.", "окт.", "нояб.", "дек." };

    /// "27 Nov".
    string day_month (DateTime at) {
        var m = at.get_month () - 1;
        if (L.current () == "zh-Hans") {
            return "%d月%d日".printf (m + 1, at.get_day_of_month ());
        }
        return "%d %s".printf (at.get_day_of_month (), L.current () == "ru" ? MONTHS_RU[m] : MONTHS_EN[m]);
    }

    string time_of (DateTime at) {
        if (L.current () != "en") {
            return at.format ("%H:%M");
        }
        var h = at.get_hour ();
        return "%d:%02d %s".printf (h % 12 == 0 ? 12 : h % 12, at.get_minute (), h < 12 ? "AM" : "PM");
    }

    /// A moment: the time today, a day and a time otherwise.
    public string? moment (int64 seconds) {
        var at = local (seconds);
        if (at == null) {
            return null;
        }
        var now = new DateTime.now_local ();
        var time = time_of (at);
        if (same_day (at, now)) {
            return time;
        }
        if (same_day (at, now.add_days (-1))) {
            return L.t ("yesterday") + ", " + time;
        }
        return day_month (at) + ", " + time;
    }

    bool same_day (DateTime a, DateTime b) {
        return a.get_year () == b.get_year () && a.get_day_of_year () == b.get_day_of_year ();
    }

    /// A day, as "27 Nov 2026".
    public string? day (int64 seconds) {
        var at = local (seconds);
        if (at == null) {
            return null;
        }
        if (L.current () == "zh-Hans") {
            return "%d年%s".printf (at.get_year (), day_month (at));
        }
        return "%s %d".printf (day_month (at), at.get_year ());
    }

    /// How long ago, as "3 hours ago".
    public string? ago (int64 seconds) {
        var at = local (seconds);
        if (at == null) {
            return null;
        }
        var span = new DateTime.now_local ().difference (at) / TimeSpan.MINUTE;
        if (span < 60) {
            return L.n ("%d minutes ago", int64.max (1, span));
        }
        if (span < 60 * 24) {
            return L.n ("%d hours ago", span / 60);
        }
        return L.n ("%d days ago", span / (60 * 24));
    }

    /// How long a connection has been open.
    public string age (int64 start) {
        var seconds = int64.max (0, new DateTime.now_utc ().to_unix () - start);
        if (seconds < 60) {
            return L.f ("%d s", (int) seconds);
        }
        if (seconds < 3600) {
            return L.f ("%d min", (int) (seconds / 60));
        }
        return L.f ("%d h", (int) (seconds / 3600));
    }

    /// The flag of a country, as the emoji of its two letters.
    public string flag (string? code) {
        if (code == null || code.length != 2) {
            return "";
        }
        var up = code.up ();
        if (!up[0].isalpha () || !up[1].isalpha ()) {
            return "";
        }
        var sb = new StringBuilder ();
        sb.append_unichar ((unichar) (0x1F1E6 + up[0] - 'A'));
        sb.append_unichar ((unichar) (0x1F1E6 + up[1] - 'A'));
        return sb.str;
    }

    HashTable<string, string>? countries;

    /// The name of a country in the language shown, from the list the system
    /// keeps (iso-codes); the code when there is none.
    public string country (string code) {
        var up = code.up ();
        if (countries == null) {
            countries = new HashTable<string, string> (str_hash, str_equal);
            try {
                var parser = new Json.Parser ();
                parser.load_from_file ("/usr/share/iso-codes/json/iso_3166-1.json");
                var root = parser.get_root ();
                if (root != null && root.get_node_type () == Json.NodeType.OBJECT) {
                    J.each_obj (root.get_object (), "3166-1", (o) => {
                        var name = J.str (o, "common_name");
                        countries[J.str (o, "alpha_2")] = name != "" ? name : J.str (o, "name");
                    });
                }
            } catch (Error e) {
            }
        }
        var name = countries.lookup (up);
        if (name == null) {
            return up;
        }
        if (L.current () == "en") {
            return name;
        }
        return translated (name);
    }

    HashTable<string, string>? country_words;
    string? country_lang;

    /// The name in the language shown, from the catalogue iso-codes keeps for
    /// it. Read here rather than with gettext: gettext follows the language
    /// of the system, which the window may not show.
    string translated (string name) {
        if (country_words == null || country_lang != L.current ()) {
            country_lang = L.current ();
            country_words = catalogue ("/usr/share/locale/%s/LC_MESSAGES/iso_3166-1.mo".printf (country_lang == "zh-Hans" ? "zh_CN" : country_lang));
        }
        var word = country_words.lookup (name);
        if (word == null) {
            return name;
        }
        return word;
    }

    /// The translations of a gettext catalogue (.mo): original → translated.
    HashTable<string, string> catalogue (string path) {
        var map = new HashTable<string, string> (str_hash, str_equal);
        uint8[] data;
        try {
            FileUtils.get_data (path, out data);
        } catch (Error e) {
            return map;
        }
        uint32 magic = 0x950412deU;
        bool swap = mo_word (data, 0, false) != magic;
        if (swap && mo_word (data, 0, true) != magic) {
            return map;
        }
        var n = mo_word (data, 8, swap);
        var originals = mo_word (data, 12, swap);
        var translations = mo_word (data, 16, swap);
        // A damaged count must not walk past the file.
        if ((int64) originals + (int64) n * 8 > data.length || (int64) translations + (int64) n * 8 > data.length) {
            return map;
        }
        for (uint32 i = 0; i < n; i++) {
            var key = mo_text (data, originals + i * 8, swap);
            var value = mo_text (data, translations + i * 8, swap);
            if (key != null && key != "" && value != null && value != "") {
                map[key] = value;
            }
        }
        return map;
    }

    uint32 mo_word (uint8[] d, uint32 at, bool swap) {
        if ((int64) at + 4 > d.length) {
            return 0;
        }
        uint32 v = (uint32) d[at] | ((uint32) d[at + 1] << 8) | ((uint32) d[at + 2] << 16) | ((uint32) d[at + 3] << 24);
        if (swap) {
            v = (v >> 24) | ((v >> 8) & 0xff00) | ((v << 8) & 0xff0000) | (v << 24);
        }
        return v;
    }

    /// The text an entry of a table of the catalogue points at.
    string? mo_text (uint8[] d, uint32 entry, bool swap) {
        var length = mo_word (d, entry, swap);
        var offset = mo_word (d, entry + 4, swap);
        if ((int64) entry + 8 > d.length || (int64) offset + length > d.length) {
            return null;
        }
        uint8* start = d;
        var text = new StringBuilder.sized (length + 1);
        text.append_len ((string) (start + offset), (ssize_t) length);
        if (!text.str.validate ()) {
            return null;
        }
        return text.str;
    }

    bool lan_cached;
    string? lan_addr;
    bool lan_watching;

    public void invalidate_lan () {
        lan_cached = false;
    }

    /// The address of this computer in the local network, if it has one: the
    /// one it reaches its default gateway from. Cached until the network or
    /// focus changes so 1 Hz stats updates do not poll /proc on the UI thread.
    public string? lan_address () {
        if (!lan_watching) {
            lan_watching = true;
            NetworkMonitor.get_default ().network_changed.connect (() => { lan_cached = false; });
        }
        if (lan_cached) {
            return lan_addr;
        }
        lan_cached = true;
        lan_addr = probe_lan_address ();
        return lan_addr;
    }

    string? probe_lan_address () {
        string text;
        try {
            FileUtils.get_contents ("/proc/net/route", out text);
        } catch (Error e) {
            return null;
        }
        foreach (var line in text.split ("\n")) {
            var f = line.split ("\t");
            if (f.length < 3 || f[1] != "00000000" || f[2] == "00000000") {
                continue;
            }
            // /proc/net/route prints the raw in_addr uint32 in host byte order.
            var gw = (uint32) uint64.parse (f[2], 16);
            var bytes = new uint8[4];
            Memory.copy (bytes, &gw, 4);
            var gateway = new InetAddress.from_bytes (bytes, SocketFamily.IPV4);
            try {
                // A datagram socket only picks its address: nothing is sent.
                var socket = new Socket (SocketFamily.IPV4, SocketType.DATAGRAM, SocketProtocol.UDP);
                socket.connect (new InetSocketAddress (gateway, 9));
                var local = ((InetSocketAddress) socket.get_local_address ()).address;
                socket.close ();
                if (local.is_site_local) {
                    return local.to_string ();
                }
            } catch (Error e) {
            }
        }
        return null;
    }

    /// The built-in policies have names for people; imported ones keep their own.
    public string policy_title (string name) {
        switch (name) {
        case "all":
            return L.t ("Everything through the server");
        case "lan-direct":
            return L.t ("Local addresses direct");
        case "ae-direct":
            return L.t ("UAE direct");
        case "by-direct":
            return L.t ("Belarus direct");
        case "cn-direct":
            return L.t ("China direct");
        case "cu-direct":
            return L.t ("Cuba direct");
        case "ir-direct":
            return L.t ("Iran direct");
        case "ru-direct":
            return L.t ("Russia direct");
        case "sa-direct":
            return L.t ("Saudi Arabia direct");
        case "tr-direct":
            return L.t ("Turkey direct");
        case "vn-direct":
            return L.t ("Vietnam direct");
        default:
            return name;
        }
    }

    /// One line on what a policy does.
    public string policy_about (Policy p) {
        switch (p.name) {
        case "all":
            return L.t ("All traffic goes through the server.");
        case "lan-direct":
            return L.t ("The home network and local addresses go directly, the rest through the server.");
        case "ae-direct":
            return L.t ("Emirati sites go directly, the rest through the server.");
        case "by-direct":
            return L.t ("Belarusian sites go directly, the rest through the server.");
        case "cn-direct":
            return L.t ("Chinese sites go directly, the rest through the server.");
        case "cu-direct":
            return L.t ("Cuban sites go directly, the rest through the server.");
        case "ir-direct":
            return L.t ("Iranian sites go directly, the rest through the server.");
        case "ru-direct":
            return L.t ("Russian sites go directly, the rest through the server.");
        case "sa-direct":
            return L.t ("Saudi sites go directly, the rest through the server.");
        case "tr-direct":
            return L.t ("Turkish sites go directly, the rest through the server.");
        case "vn-direct":
            return L.t ("Vietnamese sites go directly, the rest through the server.");
        default:
            return L.n ("Imported, %d rules", p.rules);
        }
    }
}
