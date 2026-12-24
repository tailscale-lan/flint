// The choice of core in the settings: a row for each build of mihomo the
// host offers, as the other apps lay it out. The buttons do the choosing,
// and a line shows as in use only once it is there and chosen: a core that
// is not downloaded never looks picked.
public class Flint.CoresGroup : Object {
    unowned Agent agent;
    public Adw.PreferencesGroup group;
    Gtk.Label note;
    GenericArray<Row> rows = new GenericArray<Row> ();
    // The lines the rows are for, in order: the rows are made again only
    // when they change, so a button keeps the focus across updates.
    string shown = "";
    // Lines a request was sent for and not answered yet.
    GenericSet<string> working = new GenericSet<string> (str_hash, str_equal);
    bool closed;

    class Row : Object {
        public string id;
        public Adw.PreferencesRow row;
        public Gtk.Label version;
        public Gtk.Label error;
        public Gtk.Box in_use;
        public Gtk.Box downloading;
        public Gtk.Label progress;
        public Gtk.Spinner spinner;
        public Gtk.Button use;
        public Gtk.Button remove;
        public Gtk.Button download;
    }

    public CoresGroup (Agent agent) {
        this.agent = agent;
        group = new Adw.PreferencesGroup ();
        group.title = L.t ("Core");
        group.description = L.t ("Choose the build of mihomo that runs. Each one comes with this version of Flint and is checked against the release's signature.");
        // Not a row: the group puts it under the list.
        note = Ui.label ("", { "dim-label", "caption" });
        note.wrap = true;
        note.margin_top = 8;
        note.margin_start = note.margin_end = 6;
        group.add (note);
    }

    public void close () {
        closed = true;
    }

    /// Product names, not translated.
    static string title_of (string id) {
        return id.length == 0 ? id : id.substring (0, 1).up () + id.substring (1);
    }

    static unowned string about (string id) {
        switch (id) {
        case "compat":
            return L.t ("Flint's build of mihomo: the fork's browser fingerprints and fixes for Xray servers.");
        case "mainline":
            return L.t ("mihomo as its authors release it, without the fork's fingerprints: chrome155 runs as chrome.");
        case "full":
            return L.t ("Recommended. Compat with the fork's Xray client features: Finalmask, Mux.Cool, MASQUE, XDRIVE. Flint's import does not write their settings yet.");
        }
        return "";
    }

    Row make_row (CoreLine line) {
        var r = new Row ();
        r.id = line.id;

        var title = Ui.label (title_of (line.id));
        var heading = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 8);
        heading.append (title);
        if (line.built_in) {
            var tag = Ui.label (L.t ("Built in"), { "caption", "core-tag" });
            tag.valign = Gtk.Align.CENTER;
            heading.append (tag);
        }
        r.version = Ui.label ("", { "dim-label", "caption", "numeric" });
        var text = Ui.label (about (line.id), { "dim-label", "caption" });
        text.wrap = true;
        text.visible = text.label != "";
        r.error = Ui.label ("", { "error", "caption" });
        r.error.wrap = true;
        r.error.selectable = true;

        var words = new Gtk.Box (Gtk.Orientation.VERTICAL, 3);
        words.hexpand = true;
        words.valign = Gtk.Align.CENTER;
        words.append (heading);
        words.append (r.version);
        words.append (text);
        words.append (r.error);

        // In use reads as the mark of a choice, in the accent colour.
        r.in_use = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
        r.in_use.add_css_class ("accent");
        r.in_use.append (new Gtk.Image.from_icon_name ("object-select-symbolic"));
        r.in_use.append (Ui.label (L.t ("In use")));

        r.downloading = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 8);
        r.spinner = new Gtk.Spinner ();
        r.progress = Ui.label ("", { "dim-label", "numeric" });
        r.downloading.append (r.spinner);
        r.downloading.append (r.progress);

        var id = line.id;
        r.use = new Gtk.Button.with_label (L.t ("Use"));
        r.use.clicked.connect (() => use_core.begin (id));
        r.download = new Gtk.Button.with_label (L.t ("Download"));
        r.download.clicked.connect (() => use_core.begin (id));
        r.remove = new Gtk.Button.with_label (L.t ("Remove"));
        r.remove.clicked.connect (() => remove_core.begin (id));

        var side = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
        side.valign = Gtk.Align.CENTER;
        side.append (r.in_use);
        side.append (r.downloading);
        side.append (r.remove);
        side.append (r.use);
        side.append (r.download);

        var box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 12);
        box.margin_start = box.margin_end = 12;
        box.margin_top = box.margin_bottom = 10;
        box.append (words);
        box.append (side);

        r.row = new Adw.PreferencesRow ();
        // What the row is called for search and for a screen reader.
        r.row.title = title_of (line.id);
        r.row.activatable = false;
        r.row.child = box;
        return r;
    }

    void show_row (Row r, CoreLine line, CoresState cores) {
        r.version.label = line.mihomo != "" ? "mihomo " + line.mihomo : "";
        r.version.visible = line.mihomo != "";
        r.error.label = line.error;
        r.error.visible = line.error != "";

        // The line that runs from the next start: a chosen line not yet
        // downloaded for this version does not look chosen.
        var chosen = line.id == cores.active && line.state == "ready";
        var loading = line.state == "downloading";
        var waiting = line.id in working;
        r.in_use.visible = chosen;
        r.downloading.visible = loading;
        r.spinner.spinning = loading;
        if (loading) {
            r.progress.label = L.f ("Downloading… %d%%", (int) Math.floor (line.progress * 100));
        }
        // A line in use that is not chosen runs only until the chosen one is
        // downloaded, so it can still be chosen.
        var selected = line.id == cores.selected;
        r.use.visible = !selected && line.state == "ready";
        r.remove.visible = r.use.visible && !chosen && !line.built_in;
        r.download.visible = line.state == "absent";
        r.use.sensitive = r.remove.sensitive = r.download.sensitive = !waiting;
    }

    public void update () {
        if (closed) {
            return;
        }
        var cores = agent.app.cores;
        group.visible = cores != null && cores.lines.length > 0;
        if (!group.visible) {
            return;
        }
        // A copy built by hand runs only the built-in core.
        var lines = new GenericArray<CoreLine> ();
        foreach (var line in cores.lines) {
            if (cores.can_download || line.built_in) {
                lines.add (line);
            }
        }
        var ids = new StringBuilder ();
        foreach (var line in lines) {
            ids.append (line.id).append_c ('\n');
        }
        if (ids.str != shown) {
            foreach (var r in rows) {
                group.remove (r.row);
            }
            rows = new GenericArray<Row> ();
            // The rows go before the note, which the group keeps under them.
            group.remove (note);
            foreach (var line in lines) {
                var r = make_row (line);
                rows.add (r);
                group.add (r.row);
            }
            group.add (note);
            shown = ids.str;
        }
        for (int i = 0; i < lines.length; i++) {
            show_row (rows[i], lines[i], cores);
        }

        var st = agent.s.status;
        string[] notes = {};
        if (!cores.can_download) {
            notes += L.t ("Other cores come with the releases on GitHub; this copy was built by hand.");
        }
        // In the tunnel the next connection takes the chosen core only once
        // the helper is updated, so that is the one note then.
        if (st.core_pending) {
            notes += L.t ("The tunnel runs the chosen core once the helper is updated.");
        } else if (st.running && st.core != null && st.core.line != "" && st.core.line != cores.active) {
            notes += L.t ("Takes effect at the next connection.");
        }
        note.label = string.joinv ("\n", notes);
        note.visible = notes.length > 0;
    }

    /// Chooses a line, downloading it first when it is not there; the rows
    /// show the download while the reply waits for it.
    async void use_core (string id) {
        working.add (id);
        update ();
        var reply = yield agent.use_core (id);
        done (id, reply);
    }

    async void remove_core (string id) {
        working.add (id);
        update ();
        var reply = yield agent.remove_core (id);
        done (id, reply);
    }

    void done (string id, Reply reply) {
        working.remove (id);
        update ();
        if (!reply.ok) {
            Ui.say.begin (L.t ("The core was not changed"), reply.error);
        }
    }
}
