// The routing page: the policies, to pick one, write one or bring one from a
// rules file, as RoutingPage.cs and RoutingView.swift draw it.
public class Flint.PoliciesPage : Object, Flint.Page {
    unowned MainWindow window;
    Agent agent { get { return window.agent; } }

    Gtk.Box root;
    Gtk.Stack stack;
    Gtk.ListBox list;
    Adw.StatusPage empty;
    Gtk.MenuButton add_button;
    Gtk.PopoverMenu? menu;
    SimpleActionGroup row_actions;
    // The policies the rows show, in their order, and the one a menu is about.
    Policy[] rows = {};
    Policy? menu_policy;
    string key = "";
    int reading;

    public string name { get { return "routing"; } }
    public Gtk.Widget view { get { return root; } }
    public string title { owned get { return L.t ("Routing"); } }
    public Gtk.Widget? tools { get { return add_button; } }

    public PoliciesPage (MainWindow window) {
        this.window = window;

        list = new Gtk.ListBox ();
        list.selection_mode = Gtk.SelectionMode.SINGLE;
        // A click picks a row to act on; a double click or Enter uses it.
        list.activate_on_single_click = false;
        list.add_css_class ("navigation-sidebar");
        list.add_css_class ("policy-list");
        list.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Routing"), -1);
        list.row_activated.connect ((row) => {
            var p = policy_of (row);
            if (p != null) {
                agent.select_policy (p.name);
            }
        });
        var keys = new Gtk.EventControllerKey ();
        // Before the rows: they would pass the key on to the list's own bindings.
        keys.propagation_phase = Gtk.PropagationPhase.CAPTURE;
        keys.key_pressed.connect ((keyval, code, state) => {
            if (keyval == Gdk.Key.Delete || keyval == Gdk.Key.KP_Delete) {
                delete_policy (chosen ());
                return true;
            }
            // The menu of a row from the keys: the Menu key, or Shift+F10.
            if (keyval == Gdk.Key.Menu || (keyval == Gdk.Key.F10 && (state & Gdk.ModifierType.SHIFT_MASK) != 0)) {
                var row = list.get_selected_row ();
                if (row != null) {
                    open_menu (row, 24, row.get_height () / 2);
                }
                return true;
            }
            return false;
        });
        list.add_controller (keys);
        // The menu is made for the row under the click.
        var click = new Gtk.GestureClick ();
        click.button = Gdk.BUTTON_SECONDARY;
        click.pressed.connect ((n, x, y) => {
            var row = list.get_row_at_y ((int) y);
            if (row == null) {
                return;
            }
            list.select_row (row);
            Graphene.Point at;
            list.compute_point (row, Graphene.Point () { x = (float) x, y = (float) y }, out at);
            open_menu (row, at.x, at.y);
        });
        list.add_controller (click);

        var scroller = new Gtk.ScrolledWindow ();
        scroller.add_css_class ("undershoot-top");
        scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
        scroller.vexpand = true;
        scroller.child = list;

        var empty_button = new Gtk.Button.with_label (L.t ("Import from File…"));
        empty_button.add_css_class ("pill");
        empty_button.add_css_class ("suggested-action");
        empty_button.halign = Gtk.Align.CENTER;
        empty_button.action_name = "win.import-policy";
        empty = new Adw.StatusPage ();
        empty.icon_name = "mail-forward-symbolic";
        empty.title = L.t ("No policies");
        empty.description = L.t ("Choose a rules file: one rule per line, ending with MATCH.");
        empty.child = empty_button;
        empty.vexpand = true;

        stack = new Gtk.Stack ();
        stack.vexpand = true;
        stack.add_named (scroller, "list");
        stack.add_named (empty, "empty");

        root = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        root.add_css_class ("routing-page");
        root.append (stack);
        Ui.accept_drops (root, (file) => import_file.begin (file), (text) => {
            if (text.length > Importer.LIMIT) {
                Ui.say.begin (L.t ("The policy was not imported"), L.t ("The text is larger than 1 MB: a rules file is smaller."));
            } else {
                import_text (text, "policy");
            }
        });

        var add = new Menu ();
        add.append (L.t ("New Policy…"), "win.new-policy");
        add.append (L.t ("Import from File…"), "win.import-policy");
        add_button = new Gtk.MenuButton ();
        add_button.icon_name = "list-add-symbolic";
        add_button.menu_model = add;
        add_button.tooltip_text = L.t ("Add a policy");

        add_row_actions ();
        add_window_actions ();
    }

    public void close () {
        if (menu != null) {
            menu.unparent ();
            menu = null;
        }
        menu_policy = null;
        root = null;
        stack = null;
        list = null;
        empty = null;
        add_button = null;
        row_actions = null;
    }

    /// The keys of the other apps: Ctrl+N writes a new policy, from any page.
    void add_window_actions () {
        window_action ("new-policy", { "<Control>n" }, () => new_policy ());
        window_action ("import-policy", {}, () => import_policy ());
    }

    void window_action (string name, string[] accels, owned Ui.Act act) {
        var a = new SimpleAction (name, null);
        a.activate.connect (() => {
            window.show_page ("routing");
            // Out of the menu the action came from, if any: in a closed
            // menu the keys of the window would reach nothing.
            focus_list ();
            act ();
        });
        // Off under a dialog: one editor at a time.
        window.add_keyed (a, accels);
    }

    /// What the menu of a row does.
    void add_row_actions () {
        row_actions = new SimpleActionGroup ();
        row_action ("use", () => agent.select_policy (menu_policy.name));
        row_action ("edit", () => edit (menu_policy));
        row_action ("duplicate", () => duplicate (menu_policy));
        row_action ("delete", () => delete_policy (menu_policy));
        root.insert_action_group ("policy", row_actions);
    }

    void row_action (string name, owned Ui.Act act) {
        var a = new SimpleAction (name, null);
        a.activate.connect (() => {
            // The focus leaves the menu first: a dialog gives it back, when
            // it closes, to where it was, and in a closed menu the keys of
            // the window would reach nothing.
            if (menu != null) {
                menu.popdown ();
            }
            focus_list ();
            if (menu_policy != null) {
                act ();
            }
        });
        row_actions.add_action (a);
    }

    void enable (string name, bool on) {
        ((SimpleAction) row_actions.lookup_action (name)).set_enabled (on);
    }

    /// Opens the menu of a row at a point of it.
    void open_menu (Gtk.ListBoxRow row, double x, double y) {
        menu_policy = policy_of (row);
        if (menu_policy == null) {
            return;
        }
        enable ("edit", !menu_policy.builtin);
        enable ("delete", removable (menu_policy));
        var m = new Menu ();
        var top = new Menu ();
        top.append (L.t ("Use This Policy"), "policy.use");
        m.append_section (null, top);
        var middle = new Menu ();
        middle.append (L.t ("Edit…"), "policy.edit");
        middle.append (L.t ("Duplicate…"), "policy.duplicate");
        m.append_section (null, middle);
        var bottom = new Menu ();
        bottom.append (L.t ("Delete"), "policy.delete");
        m.append_section (null, bottom);
        Ui.popup_menu (ref menu, root, row, x, y, m, list);
    }

    void focus_list () {
        var row = list.get_selected_row () ?? list.get_row_at_index (0);
        if (row != null) {
            row.grab_focus ();
        }
    }

    Policy? policy_of (Gtk.ListBoxRow? row) {
        if (row == null) {
            return null;
        }
        var i = row.get_index ();
        return i >= 0 && i < rows.length ? rows[i] : null;
    }

    Policy? chosen () {
        return policy_of (list.get_selected_row ());
    }

    public void update (bool force) {
        var s = agent.s;
        var sb = new StringBuilder ();
        sb.append_printf ("%s|%s|%s|", s.loaded.to_string (), s.view.policy, L.current ());
        foreach (var p in s.view.policies) {
            sb.append_printf ("%s%s%d;", p.name, p.builtin ? "*" : "", p.rules);
        }
        if (!force && sb.str == key) {
            return;
        }
        key = sb.str;

        // The list keeps what was chosen, and the focus if it had it.
        var was = chosen ();
        var focus = window.get_focus ();
        var had_focus = focus != null && focus.is_ancestor (list);
        Gtk.Widget? child;
        while ((child = list.get_first_child ()) != null) {
            list.remove (child);
        }
        rows = {};
        foreach (var p in s.view.policies) {
            rows += p;
            var row = make_row (p, p.name == s.view.policy);
            list.append (row);
            if (was != null && p.name == was.name) {
                list.select_row (row);
            }
        }
        if (had_focus) {
            focus_list ();
        }
        stack.visible_child_name = s.loaded && rows.length == 0 ? "empty" : "list";
    }

    // The picture of a policy, as the other apps draw it.
    static string icon_of (Policy p) {
        switch (p.name) {
        case "all":
            return "flint-globe-symbolic";
        case "lan-direct":
            return "go-home-symbolic";
        case "ae-direct":
        case "by-direct":
        case "cn-direct":
        case "cu-direct":
        case "ir-direct":
        case "ru-direct":
        case "sa-direct":
        case "tr-direct":
        case "vn-direct":
            return "mail-forward-symbolic";
        default:
            return "text-x-generic-symbolic";
        }
    }

    static string tint_of (Policy p) {
        switch (p.name) {
        case "all":
            return "blue";
        case "lan-direct":
            return "teal";
        case "cn-direct":
            return "red";
        case "ae-direct":
        case "by-direct":
        case "cu-direct":
        case "ir-direct":
        case "ru-direct":
        case "sa-direct":
        case "tr-direct":
        case "vn-direct":
            return "indigo";
        default:
            return "gray";
        }
    }

    /// An icon on a rounded square of its colour.
    public static Gtk.Image tile (string icon, string tint, int side = 30) {
        var image = new Gtk.Image.from_icon_name (icon);
        image.pixel_size = side / 2;
        image.width_request = side;
        image.height_request = side;
        image.valign = Gtk.Align.CENTER;
        image.add_css_class ("policy-tile");
        image.add_css_class (tint);
        return image;
    }

    Gtk.ListBoxRow make_row (Policy p, bool in_use) {
        var row = new Adw.ActionRow ();
        var title_text = Markup.escape_text (Fmt.policy_title (p.name));
        row.title = in_use ? "<b>" + title_text + "</b>" : title_text;
        row.subtitle = Markup.escape_text (Fmt.policy_about (p));
        row.title_lines = 1;
        row.subtitle_lines = 1;
        // An action row takes activation only from a widget of its own
        // unless told otherwise; here the row is the choice.
        row.activatable = true;
        row.add_prefix (tile (icon_of (p), tint_of (p)));
        if (in_use) {
            var check = new Gtk.Image.from_icon_name ("object-select-symbolic");
            check.add_css_class ("accent");
            check.tooltip_text = L.t ("Selected");
            check.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Selected"), -1);
            row.add_suffix (check);
        }
        return row;
    }

    /// An imported policy that is not the one in use can go.
    bool removable (Policy p) {
        return !p.builtin && p.name != agent.s.view.policy;
    }

    void delete_policy (Policy? p) {
        if (p == null || !removable (p)) {
            list.error_bell ();
            return;
        }
        var policy = p.name;
        Ui.ask.begin (L.f ("Delete the policy “%@”?", policy), L.t ("To get it back, you will have to import it again."), L.t ("Delete"), true, (obj, res) => {
            if (!Ui.ask.end (res)) {
                return;
            }
            var r = new Request ("policyRemove");
            r.name = policy;
            agent.do.begin (r, false, () => refocus ());
        });
    }

    /// The row that had the focus may be gone when a dialog closes: the list
    /// changed under it. The focus comes back to the list, not to whatever
    /// GTK finds next.
    void refocus () {
        Idle.add (() => {
            if (list != null && list.get_mapped ()) {
                focus_list ();
            }
            return Source.REMOVE;
        });
    }

    void open_editor (PolicyDocument doc, string? original) {
        PolicyEditor.open (window, doc, original).closed.connect (refocus);
    }

    /// Opens the editor on a new, empty policy.
    public void new_policy () {
        var doc = new PolicyDocument.from_json (new Json.Object ());
        doc.listed = true;
        open_editor (doc, null);
    }

    public delegate void Opened (PolicyDocument doc);

    void read (string policy, owned Opened then) {
        // Only the last asked opens, and not over a dialog: a slow answer
        // does not open a second editor.
        var id = ++reading;
        var r = new Request ("policyRead");
        r.name = policy;
        agent.do.begin (r, true, (obj, res) => {
            var reply = agent.do.end (res);
            if (id != reading || window.visible_dialog != null) {
                return;
            }
            if (reply.document != null) {
                then (reply.document);
            } else {
                Ui.say.begin (L.t ("The policy could not be opened"), reply.error);
            }
        });
    }

    /// An imported policy opens for editing; a built-in one stays as it is,
    /// and a copy of it can be changed.
    void edit (Policy p) {
        if (p.builtin) {
            return;
        }
        var policy = p.name;
        read (policy, (doc) => open_editor (doc, policy));
    }

    void duplicate (Policy p) {
        var policy = p.name;
        read (policy, (doc) => {
            // A name no policy has yet: a second copy does not replace the first.
            var name = policy + "-copy";
            for (int n = 2; exists (agent, name); n++) {
                name = "%s-copy-%d".printf (policy, n);
            }
            doc.name = name;
            open_editor (doc, null);
        });
    }

    /// The name a policy is kept under, in the form the engine takes.
    public static string slug (string name) {
        // By characters, as the other apps do: one dash for "é", not two.
        var sb = new StringBuilder ();
        var text = name.strip ().down ();
        int i = 0;
        unichar c;
        while (text.get_next_char (ref i, out c)) {
            sb.append_c (c < 128 && (((char) c).isalnum () || c == '-' || c == '_') ? (char) c : '-');
        }
        return sb.str;
    }

    public static bool exists (Agent agent, string name) {
        foreach (var p in agent.s.view.policies) {
            if (p.name == name) {
                return true;
            }
        }
        return false;
    }

    public void import_policy () {
        var dialog = new Gtk.FileDialog ();
        dialog.title = L.t ("Import a Policy…").replace ("…", "");
        string[] patterns = { "*.txt", "*.list", "*.conf" };
        var rules = Ui.file_filter (string.joinv (";", patterns), patterns);
        dialog.filters = Ui.file_filters ({ rules });
        dialog.default_filter = rules;
        dialog.open.begin (window, null, (obj, res) => {
            try {
                var file = dialog.open.end (res);
                if (file != null) {
                    import_file.begin (file);
                }
            } catch (Error e) {
                // Dismissed: nothing to say.
            }
        });
    }

    async void import_file (File file) {
        var text = yield Ui.read_small_file (file, Importer.LIMIT, L.t ("The policy was not imported"));
        if (text == null) {
            return;
        }
        var name = file.get_basename () ?? "policy";
        var dot = name.last_index_of_char ('.');
        import_text (text, dot > 0 ? name.substring (0, dot) : name);
    }

    void import_text (string text, string suggested) {
        var r = new Request ("policyImport");
        r.name = slug (suggested);
        r.text = text;
        agent.change.begin (r, true, (obj, res) => {
            var reply = agent.change.end (res);
            if (!reply.ok) {
                Ui.say.begin (L.t ("The policy was not imported"), reply.error);
            }
        });
    }
}
