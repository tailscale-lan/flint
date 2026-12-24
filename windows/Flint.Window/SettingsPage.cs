using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Input;

namespace Flint;

/// The settings page: three tabs (General, Network, System), each scrolled
/// inside the page, with groups of rows of a name and its control.
public sealed class SettingsPage : IPage
{
    readonly MainWindow window;
    Agent A => window.Agent;
    readonly Grid root = new();
    readonly StackPanel tabs = new() { Orientation = Orientation.Horizontal, MaxWidth = 760, Margin = new Thickness(24, 4, 24, 12), HorizontalAlignment = HorizontalAlignment.Stretch };
    readonly ScrollViewer scroll = new()
    {
        VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
        HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
    };
    readonly Dictionary<string, StackPanel> tabPanels = new();
    readonly Dictionary<string, RadioButton> tabButtons = new();
    readonly Dictionary<string, double> scrollOffsets = new();
    readonly List<Action> committers = new();
    // Made anew with the rows: a control is not moved from one row to another.
    CheckBox protect = null!, login = null!, autoConnect = null!, lan = null!, pirateIcon = null!;
    TextBox port = null!, auth = null!, dns = null!;
    Button hotKey = null!, removeHelper = null!, updateButton = null!;
    CheckBox autoUpdate = null!;
    TextBlock updateTitle = null!, updateNote = null!;
    FrameworkElement telemetryGroup = null!, telemetryDisabled = null!;
    CheckBox sendCrashReports = null!, sendUsageStats = null!;
    TextBlock telemetryQueue = null!;
    Button clearTelemetry = null!;
    FrameworkElement coreGroup = null!;
    StackPanel coreRows = null!;
    TextBlock coreNote = null!;
    FrameworkElement coreNoteRow = null!;
    readonly List<CoreRow> cores = new();
    // What the rows were made for: they are made again when it changes.
    string coresShape = "";
    // The lines a useCore or removeCore waits on: their buttons wait too.
    readonly HashSet<string> coreAsking = new();
    bool settingConsent, clearingTelemetry;
    bool filling, fillingTabs, recording, built, saying, removing;
    string shownLang = "";

    public SettingsPage(MainWindow window)
    {
        this.window = window;
        root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        Grid.SetRow(tabs, 0);
        Grid.SetRow(scroll, 1);
        root.Children.Add(tabs);
        root.Children.Add(scroll);
    }

    void Make()
    {
        committers.Clear();
        protect = Switch();
        login = Switch();
        autoConnect = Switch();
        lan = Switch();
        pirateIcon = Switch();
        // The number is checked here, not clamped: a wrong one is said, not changed.
        port = Ui.Field("", "", 110);
        auth = Ui.Field(L.T("user:password"), "", 190);
        dns = Ui.Field("", "", 250);
        hotKey = new() { MinWidth = 150 };
        removeHelper = new() { Content = L.T("Remove") };
        removeHelper.Click += async (_, _) =>
        {
            removing = true;
            Update(false);
            var reply = await A.RemoveHelper();
            removing = false;
            Update(false);
            if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The helper was not removed"), reply.Error!);
        };
        updateTitle = Ui.Text("", 14, null, null, wrap: true);
        updateNote = Ui.Text("", 12, null, Ui.Secondary, wrap: true);
        updateButton = new() { MinWidth = 150 };
        updateButton.Click += (_, _) => UpdateClicked();
        autoUpdate = Switch();
        Toggled(autoUpdate, on => A.SetAutoUpdate(on));
        Toggled(protect, on => A.SetProtect(on));
        Toggled(autoConnect, on => A.SetAutoConnect(on));
        Toggled(lan, on => A.SetLan(on));
        Toggled(pirateIcon, on => window.SetPirateIcon(on));
        Toggled(login, async on =>
        {
            var reply = await A.SetLogin(on);
            if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The setting was not changed"), reply.Error!);
        });
        Commit(port, async value =>
        {
            if (!int.TryParse(value, out var v) || v < 1024 || v > 65535)
            {
                // The port in use stays, as on macOS.
                filling = true;
                port.Text = A.S.View.Port.ToString();
                filling = false;
                await Ui.Say(L.T("The setting was not changed"), L.T("The local port is a whole number from 1024 to 65535."));
                return;
            }
            A.SetPort(v);
        });
        Commit(auth, A.SetAuth);
        Commit(dns, A.SetDns);
        hotKey.Click += (_, _) => { recording = true; hotKey.Content = L.T("Press the keys…"); };
        hotKey.PreviewKeyDown += Record;
        hotKey.LostKeyboardFocus += (_, _) => { recording = false; ShowHotKey(); };
    }

    static CheckBox Switch() => new() { Style = Ui.Style("Switch"), HorizontalAlignment = HorizontalAlignment.Right };

    /// A switch turned by the person: by a click, the keyboard or Narrator,
    /// which toggles it without a click.
    void Toggled(CheckBox box, Action<bool> turned)
    {
        box.Checked += (_, _) => { if (!filling) turned(true); };
        box.Unchecked += (_, _) => { if (!filling) turned(false); };
    }

    /// A field is taken when Enter is pressed, the focus leaves it, a tab is
    /// switched, or the page closes: once for what was typed. What the engine
    /// then says is put in the field again, and the next value typed is taken anew.
    void Commit(TextBox box, Action<string> action)
    {
        string? sent = null;
        void Take()
        {
            var value = box.Text.Trim();
            if (value == sent) return;
            sent = value;
            action(value);
        }
        committers.Add(Take);
        box.KeyDown += (_, e) => { if (e.Key == Key.Enter) { Take(); e.Handled = true; } };
        box.LostKeyboardFocus += (_, _) => Take();
        box.TextChanged += (_, _) => { if (filling) sent = null; };
    }

    void CommitAll()
    {
        foreach (var commit in committers) commit();
    }

    static StackPanel NewColumn() => new()
    {
        Margin = new Thickness(24, 0, 24, 24),
        MaxWidth = 760,
        HorizontalAlignment = HorizontalAlignment.Stretch,
    };

    void Build()
    {
        tabs.Children.Clear();
        tabPanels.Clear();
        tabButtons.Clear();
        recording = false;
        Make();

        AutomationProperties.SetName(tabs, L.T("Settings"));
        var groupName = "settings-tabs" + GetHashCode();
        void AddTab(string id, string title, StackPanel panel)
        {
            tabPanels[id] = panel;
            var tab = new RadioButton { Content = title, Style = Ui.Style("Tab"), GroupName = groupName };
            tab.Checked += (_, _) =>
            {
                if (fillingTabs) return;
                SwitchTab(id);
            };
            tabButtons[id] = tab;
            tabs.Children.Add(tab);
        }

        var general = NewColumn();
        Ui.Add(general, Group(
            Row(L.T("Launch at Login"), null, login),
            Row(L.T("Connect when Flint starts"), null, autoConnect),
            Row(L.T("Captain Flint icon"), L.T("Use the pirate icon for the app."), pirateIcon)), 14);
        Ui.Add(general, Group(Row(L.T("Shortcut to connect"), L.T("Works from any app."), hotKey)), 14);

        var network = NewColumn();
        Ui.Add(network, Group(
            Row(L.T("Let nothing go past Flint"),
                L.T("In TUN mode nothing leaves this computer past the tunnel, IPv6 included. If the connection breaks, the internet stays off until it is back or you turn it off; in System Proxy mode that holds for the apps that follow the system proxy. The local network always works."),
                protect)), 14);
        Ui.Add(network, Group(
            Row(L.T("Local port"), L.T("HTTP and SOCKS on 127.0.0.1"), port),
            Row(L.T("Let the local network use it"), L.T("Other devices at home can point at this computer's address and the port."), lan),
            Row(L.T("Login for other devices"), L.T("Empty asks for none. This computer is never asked."), auth)), 14);
        Ui.Add(network, Group(Row(L.T("DNS in TUN mode"), L.T("Resolves names for what goes through the tunnel."), dns)), 14);

        var system = NewColumn();
        Ui.Add(system, Group(
            Row(updateTitle, updateNote, updateButton),
            Row(L.T("Check for updates automatically"), L.T("Once a day, on GitHub."), autoUpdate)), 14);
        Ui.Add(system, MakeCores(), 14);
        Ui.Add(system, MakeTelemetry(), 14);
        var saveBackup = new Button { Content = L.T("Save a Backup…"), Margin = new Thickness(0, 0, 8, 4) };
        var restoreBackup = new Button { Content = L.T("Restore from a Backup…"), Margin = new Thickness(0, 0, 0, 4) };
        saveBackup.Click += (_, _) => SaveBackup();
        restoreBackup.Click += (_, _) => RestoreBackup();
        var backupButtons = new WrapPanel { Orientation = Orientation.Horizontal };
        backupButtons.Children.Add(saveBackup);
        backupButtons.Children.Add(restoreBackup);
        Ui.Add(system, Group(StackedRow(L.T("Backup"),
            L.T("The backup holds the keys of your servers and the addresses of your subscriptions. Keep it where others cannot read it."),
            backupButtons)), 14);
        Ui.Add(system, Group(Row(L.T("System helper"),
            L.T("Runs TUN with administrator rights and stays on the computer when Flint is gone. Remove it from a computer you leave: turning TUN on installs it again."),
            removeHelper)), 14);
        var licenseButton = new Button { Content = L.T("Source & License…") };
        licenseButton.Click += (_, _) =>
        {
            try { System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo("https://github.com/oviron/flint/blob/main/LICENSE") { UseShellExecute = true }); }
            catch (Exception) { }
        };
        Ui.Add(system, Group(Row(L.T("License"),
            L.T("GNU GPL-3.0, without warranty. Powered by mihomo (GPL-3.0) and WireGuard WFP (MIT)."),
            licenseButton)), 14);

        AddTab("general", L.T("General"), general);
        AddTab("network", L.T("Network"), network);
        AddTab("system", L.T("System"), system);

        if (!tabPanels.ContainsKey(window.SettingsTab)) window.SettingsTab = "general";
        fillingTabs = true;
        tabButtons[window.SettingsTab].IsChecked = true;
        fillingTabs = false;
        scroll.Content = tabPanels[window.SettingsTab];
        RestoreScroll(window.SettingsTab);
        built = true;
    }

    void SwitchTab(string id)
    {
        if (window.SettingsTab == id) return;
        CommitAll();
        recording = false;
        ShowHotKey();
        scrollOffsets[window.SettingsTab] = scroll.VerticalOffset;
        window.SettingsTab = id;
        scroll.Content = tabPanels[id];
        RestoreScroll(id);
    }

    void RestoreScroll(string id)
    {
        var offset = scrollOffsets.TryGetValue(id, out var saved) ? saved : 0;
        scroll.Dispatcher.BeginInvoke(
            new Action(() => scroll.ScrollToVerticalOffset(offset)),
            System.Windows.Threading.DispatcherPriority.Loaded);
    }

    /// One row: what it is, a note under it when it needs one, and its control.
    static FrameworkElement Row(string title, string? note, FrameworkElement control) =>
        Row(Ui.Text(title, 14, null, null, wrap: true), note == null ? null : Ui.Text(note, 12, null, Ui.Secondary, wrap: true), control);

    /// A row whose words change: the caller keeps them.
    static FrameworkElement Row(TextBlock title, TextBlock? note, FrameworkElement control)
    {
        var words = Ui.Column(3, title);
        if (note != null) Ui.Add(words, note, 3);
        words.VerticalAlignment = VerticalAlignment.Center;
        var line = Ui.Columns(-1, Ui.Auto);
        line.MinHeight = 40;
        line.Children.Add(words);
        control.VerticalAlignment = VerticalAlignment.Center;
        Ui.Place(line, control, 1, 16);
        return new Border { Padding = new Thickness(16, 12, 16, 12), MinHeight = 64, Child = line };
    }

    /// A row whose buttons sit cleanly under its full-width description.
    static FrameworkElement StackedRow(string title, TextBlock note, FrameworkElement? footer = null)
    {
        var stack = Ui.Column(3, Ui.Text(title, 14, null, null, wrap: true), note);
        if (footer != null) Ui.Add(stack, footer, 8);
        return new Border { Padding = new Thickness(16, 12, 16, 12), Child = stack };
    }

    static FrameworkElement StackedRow(string title, string note, FrameworkElement? footer = null) =>
        StackedRow(title, Ui.Text(note, 12, null, Ui.Secondary, wrap: true), footer);

    /// Rows that belong together, on one rounded panel with lines between them.
    static FrameworkElement Group(params FrameworkElement[] rows)
    {
        var stack = new StackPanel();
        for (int i = 0; i < rows.Length; i++)
        {
            if (i > 0) stack.Children.Add(Divider());
            stack.Children.Add(rows[i]);
        }
        return new Border
        {
            CornerRadius = new CornerRadius(8),
            BorderThickness = new Thickness(1),
            BorderBrush = Ui.B("CardStroke"),
            Background = Ui.B("Card"),
            Child = stack,
        };
    }

    static Border Divider() => new() { Height = 1, Background = Ui.B("Divider"), Margin = new Thickness(16, 0, 16, 0) };

    public FrameworkElement View => root;
    public string Title => L.T("Settings");
    public string Subtitle => "";
    public string Query { set { } }
    public void Shown() { }

    public void Hidden()
    {
        if (built) CommitAll();
        recording = false;
    }

    public void Update(bool force)
    {
        if (!built || shownLang != L.Lang)
        {
            if (built)
            {
                CommitAll();
                scrollOffsets[window.SettingsTab] = scroll.VerticalOffset;
            }
            shownLang = L.Lang;
            Build();
        }
        var s = A.S;
        filling = true;
        protect.IsChecked = s.View.Protect;
        protect.IsEnabled = !s.Busy;
        login.IsChecked = A.App.Login;
        autoConnect.IsChecked = s.View.AutoConnect;
        pirateIcon.IsChecked = window.Prefs.PirateIcon;
        // Not while the field is being typed in.
        if (!port.IsKeyboardFocusWithin) port.Text = s.View.Port.ToString();
        port.IsEnabled = lan.IsEnabled = dns.IsEnabled = !s.Busy;
        lan.IsChecked = s.View.Lan;
        if (!auth.IsKeyboardFocusWithin) auth.Text = s.View.Auth;
        auth.IsEnabled = s.View.Lan && !s.Busy;
        if (!dns.IsKeyboardFocusWithin) dns.Text = s.View.Dns;
        removeHelper.IsEnabled = s.Status.Installed && !s.Status.Running && !s.Status.Blocked && !s.Busy && !removing;
        if (!recording) ShowHotKey();
        ShowUpdate();
        ShowTelemetry();
        ShowCores();
        filling = false;
        // A value the engine refused is said once, by the window.
        if (!string.IsNullOrEmpty(s.Problem) && !saying) Problem(s.Problem!);
    }

    /// The version, what the last check found, and the one button that does
    /// the next thing: check, update, or open the release page.
    void ShowUpdate()
    {
        var u = A.App.Update ?? new UpdateState { Current = A.App.Version };
        updateTitle.Text = string.IsNullOrEmpty(u.Current) ? "Flint" : "Flint " + u.Current;
        updateNote.Text =
            !u.Enabled ? L.T("Updates come to copies installed from the GitHub releases.")
            : u.Installing ? L.T("Downloading the update…")
            : u.Checking ? L.T("Checking…")
            : !string.IsNullOrEmpty(u.Error) ? u.Error!
            : !string.IsNullOrEmpty(u.Latest) ? L.F("Version %@ is out. Updating restarts Flint.", u.Latest!)
            : u.Checked > 0 ? L.T("This is the latest version.")
            : L.T("Not checked yet.");
        updateButton.Content = !string.IsNullOrEmpty(u.Latest) && u.Enabled
            ? (u.CanInstall ? L.F("Update to %@", u.Latest!) : L.T("Download…"))
            : L.T("Check Now");
        updateButton.IsEnabled = u.Enabled && !u.Checking && !u.Installing;
        autoUpdate.IsChecked = u.Auto;
        autoUpdate.IsEnabled = u.Enabled;
    }

    void UpdateClicked()
    {
        var u = A.App.Update;
        if (u == null) return;
        if (string.IsNullOrEmpty(u.Latest)) { _ = A.CheckUpdate(); return; }
        if (u.CanInstall) { _ = A.InstallUpdate(); return; }
        if (!string.IsNullOrEmpty(u.Page))
        {
            try { System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo(u.Page!) { UseShellExecute = true }); }
            catch (Exception) { }
        }
    }

    /// One core to choose: what it is, where it stands, and what can be done with it.
    sealed class CoreRow
    {
        public string Id = "";
        public FrameworkElement View = null!;
        public TextBlock Title = null!, Version = null!, Problem = null!, State = null!;
        public FrameworkElement Check = null!;
        public Button Use = null!, Remove = null!, Download = null!;
    }

    FrameworkElement MakeCores()
    {
        cores.Clear();
        coresShape = "";
        coreRows = new StackPanel();
        coreNote = Ui.Text("", 12, null, Ui.Secondary, wrap: true);
        coreNoteRow = new Border { Padding = new Thickness(16, 12, 16, 12), Child = coreNote };
        coreGroup = Group(
            StackedRow(L.T("Core"), L.T("Choose the build of mihomo that runs. Each one comes with this version of Flint and is checked against the release's signature.")),
            coreRows);
        return coreGroup;
    }

    /// The line's name is the product's, the same in every language.
    static string CoreTitle(string id) => id.Length == 0 ? id : char.ToUpperInvariant(id[0]) + id.Substring(1);

    static string CoreAbout(string id) => id switch
    {
        "compat" => L.T("Flint's build of mihomo: the fork's browser fingerprints and fixes for Xray servers."),
        "mainline" => L.T("mihomo as its authors release it, without the fork's fingerprints: chrome155 runs as chrome."),
        "full" => L.T("Recommended. Compat with the fork's Xray client features: Finalmask, Mux.Cool, MASQUE, XDRIVE. Flint's import does not write their settings yet."),
        _ => "",
    };

    /// A small label beside a title, such as "Built in".
    static FrameworkElement Plate(string text) => new Border
    {
        CornerRadius = new CornerRadius(3),
        Padding = new Thickness(5, 0, 5, 1),
        BorderThickness = new Thickness(1),
        BorderBrush = Ui.B("Stroke"),
        Background = Ui.B("FillSecondary"),
        VerticalAlignment = VerticalAlignment.Center,
        Child = new TextBlock { Text = text, FontSize = 11, Foreground = Ui.Secondary },
    };

    CoreRow MakeCoreRow(CoreLine line)
    {
        var title = CoreTitle(line.Id);
        var r = new CoreRow { Id = line.Id, Title = Ui.Text(title, 14) };
        var head = Ui.Row(8, r.Title);
        if (line.BuiltIn) Ui.Add(head, Plate(L.T("Built in")), 8);
        r.Version = Ui.Text("", 12, null, Ui.Secondary);
        // A failed download reads like a subscription that did not refresh.
        r.Problem = Ui.Text("", 12, null, Ui.Brush(Tint.Orange), wrap: true);
        var words = Ui.Column(3, head, r.Version);
        var about = CoreAbout(line.Id);
        if (about.Length > 0) Ui.Add(words, Ui.Text(about, 12, null, Ui.Secondary, wrap: true), 3);
        Ui.Add(words, r.Problem, 3);
        words.VerticalAlignment = VerticalAlignment.Center;

        // The line in use is marked as the chosen policy is; the others have
        // buttons, so one that is not downloaded never looks chosen.
        r.Check = Ui.Glyph("\uEC61", 16, Ui.B("AccentText"));
        r.State = Ui.Text("", 12, null, Ui.Secondary);
        r.Remove = new Button { Content = L.T("Remove") };
        r.Use = new Button { Content = L.T("Use") };
        r.Download = new Button { Content = L.T("Download") };
        foreach (var b in new[] { r.Remove, r.Use, r.Download }) AutomationProperties.SetHelpText(b, title);
        r.Use.Click += (_, _) => UseCore(line.Id);
        r.Download.Click += (_, _) => UseCore(line.Id);
        r.Remove.Click += (_, _) => RemoveCore(line.Id);
        var actions = Ui.Row(8, r.Check, r.State, r.Remove, r.Use, r.Download);
        actions.VerticalAlignment = VerticalAlignment.Center;

        var grid = Ui.Columns(-1, Ui.Auto);
        grid.MinHeight = 40;
        grid.Children.Add(words);
        Ui.Place(grid, actions, 1, 16);
        r.View = new Border { Padding = new Thickness(16, 12, 16, 12), MinHeight = 64, Child = grid };
        return r;
    }

    void ShowCores()
    {
        var c = A.App.Cores;
        coreGroup.Visibility = c == null ? Visibility.Collapsed : Visibility.Visible;
        if (c == null) return;
        // A copy built by hand can only run the core it carries.
        var lines = c.CanDownload ? c.Lines : c.Lines.Where(l => l.BuiltIn).ToList();
        var shape = string.Join(";", lines.Select(l => l.Id + (l.BuiltIn ? "+" : "")));
        if (shape != coresShape)
        {
            coresShape = shape;
            cores.Clear();
            coreRows.Children.Clear();
            foreach (var line in lines)
            {
                var row = MakeCoreRow(line);
                if (cores.Count > 0) coreRows.Children.Add(Divider());
                coreRows.Children.Add(row.View);
                cores.Add(row);
            }
            coreRows.Children.Add(Divider());
            coreRows.Children.Add(coreNoteRow);
        }
        for (int i = 0; i < lines.Count; i++) ShowCore(cores[i], lines[i], c);

        var st = A.S.Status;
        var notes = new List<string>();
        if (!c.CanDownload) notes.Add(L.T("Other cores come with the releases on GitHub; this copy was built by hand."));
        // In the tunnel the next connection takes the chosen core only once
        // the helper is updated, so that is the one note then.
        if (st.CorePending) notes.Add(L.T("The tunnel runs the chosen core once the helper is updated."));
        else if (st.Running && st.Core is { Line.Length: > 0 } running && running.Line != c.Active) notes.Add(L.T("Takes effect at the next connection."));
        coreNote.Text = string.Join("\n", notes);
        var shown = notes.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        coreNoteRow.Visibility = shown;
        coreRows.Children[coreRows.Children.Count - 2].Visibility = shown;
    }

    void ShowCore(CoreRow r, CoreLine line, CoresState c)
    {
        // In use is what the next start runs: the chosen line once it is
        // downloaded, the built-in one until then.
        bool inUse = line.Id == c.Active && line.State == "ready";
        bool downloading = line.State == "downloading";
        bool ready = line.State == "ready";
        bool asking = coreAsking.Contains(line.Id);
        r.Title.FontWeight = inUse ? Ui.Semibold : FontWeights.Normal;
        r.Version.Text = line.Mihomo.Length > 0 ? "mihomo " + line.Mihomo : "";
        r.Version.Visibility = line.Mihomo.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        r.Problem.Text = line.Error;
        r.Problem.Visibility = line.Error.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        r.Check.Visibility = inUse ? Visibility.Visible : Visibility.Collapsed;
        r.State.Text = inUse ? L.T("In use")
            : downloading ? L.F("Downloading… %d%%", (int)Math.Floor(Math.Max(0, Math.Min(1, line.Progress)) * 100))
            : "";
        r.State.Visibility = r.State.Text.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        // A line in use that is not chosen runs only until the chosen one is
        // downloaded, so it can still be chosen.
        bool chosen = line.Id == c.Selected;
        r.Use.Visibility = ready && !chosen ? Visibility.Visible : Visibility.Collapsed;
        r.Remove.Visibility = ready && !inUse && !chosen && !line.BuiltIn ? Visibility.Visible : Visibility.Collapsed;
        r.Download.Visibility = line.State == "absent" ? Visibility.Visible : Visibility.Collapsed;
        r.Use.IsEnabled = r.Remove.IsEnabled = r.Download.IsEnabled = !asking;
    }

    async void UseCore(string id)
    {
        if (!coreAsking.Add(id)) return;
        Update(false);
        var reply = await A.UseCore(id);
        coreAsking.Remove(id);
        Update(false);
        if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The core was not changed"), reply.Error!);
    }

    async void RemoveCore(string id)
    {
        if (!coreAsking.Add(id)) return;
        Update(false);
        var reply = await A.RemoveCore(id);
        coreAsking.Remove(id);
        Update(false);
        if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The core was not changed"), reply.Error!);
    }

    FrameworkElement MakeTelemetry()
    {
        var crashLabel = L.T("Send crash reports");
        var statsLabel = L.T("Send usage statistics");
        sendCrashReports = Switch();
        sendUsageStats = Switch();
        AutomationProperties.SetName(sendCrashReports, crashLabel);
        AutomationProperties.SetName(sendUsageStats, statsLabel);
        Toggled(sendCrashReports, on => SetConsent(crashes: on));
        Toggled(sendUsageStats, on => SetConsent(stats: on));

        var reportProblem = new Button { Content = L.T("Report a Problem…") };
        clearTelemetry = new Button { Content = L.T("Delete Unsent") };
        var privacy = new Button { Content = L.T("What Is Sent…") };
        reportProblem.Click += async (_, _) => await TelemetryDialogs.Report(A);
        clearTelemetry.Click += (_, _) => ClearTelemetry();
        privacy.Click += (_, _) => TelemetryDialogs.OpenPrivacy(A);
        var buttons = new WrapPanel();
        foreach (var button in new[] { reportProblem, clearTelemetry, privacy })
        {
            button.Margin = new Thickness(0, 0, 8, 4);
            buttons.Children.Add(button);
        }

        var title = L.T("Reports and statistics");
        telemetryQueue = Ui.Text("", 12, null, Ui.Secondary, wrap: true);
        telemetryGroup = Group(
            Row(crashLabel, L.T("When Flint, its core or its helper fails. Otherwise a crash stays on this computer and Flint offers to send it."), sendCrashReports),
            Row(statsLabel, L.T("Short events such as a start or a connection, with fixed labels: no names, addresses or IDs."), sendUsageStats),
            StackedRow(title, telemetryQueue, buttons));
        telemetryDisabled = Group(StackedRow(title, L.T("This build sends nothing: only Flint's own builds send reports.")));
        return Ui.Column(0, telemetryGroup, telemetryDisabled);
    }

    void ShowTelemetry()
    {
        var state = A.App.Telemetry;
        var enabled = state?.Enabled == true;
        telemetryGroup.Visibility = enabled ? Visibility.Visible : Visibility.Collapsed;
        telemetryDisabled.Visibility = enabled ? Visibility.Collapsed : Visibility.Visible;
        if (state == null || !enabled) return;
        sendCrashReports.IsChecked = state.Crashes;
        sendUsageStats.IsChecked = state.Stats;
        sendCrashReports.IsEnabled = sendUsageStats.IsEnabled = !settingConsent;
        telemetryQueue.Text = state.Queued > 0
            ? L.F("Waiting to be sent: %d", state.Queued)
            : L.T("Nothing is waiting to be sent.");
        clearTelemetry.IsEnabled = state.Queued > 0 && !clearingTelemetry;
    }

    async void SetConsent(bool? crashes = null, bool? stats = null)
    {
        settingConsent = true;
        sendCrashReports.IsEnabled = sendUsageStats.IsEnabled = false;
        var reply = await A.SetConsent(crashes, stats);
        settingConsent = false;
        Update(false);
        if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The setting was not changed"), reply.Error!);
    }

    async void ClearTelemetry()
    {
        clearingTelemetry = true;
        clearTelemetry.IsEnabled = false;
        var reply = await A.ClearTelemetry();
        clearingTelemetry = false;
        Update(false);
        if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The setting was not changed"), reply.Error!);
    }

    async void Problem(string text)
    {
        saying = true;
        A.Dismiss();
        await Ui.Say(L.T("The setting was not changed"), text);
        saying = false;
    }

    void ShowHotKey() => hotKey.Content = !string.IsNullOrEmpty(A.App.HotKey.Title) ? A.App.HotKey.Title : L.T("Record Shortcut");

    /// Escape leaves the shortcut as it was, Delete clears it, a key with
    /// Ctrl, Alt or Win (or a function key alone) becomes it.
    async void Record(object sender, KeyEventArgs e)
    {
        if (!recording) return;
        var key = (uint)KeyInterop.VirtualKeyFromKey(e.Key == Key.System ? e.SystemKey : e.Key);
        e.Handled = true;
        // Ctrl, Shift, Alt and Win on their own wait for the key they go with.
        if (key is 0x10 or 0x11 or 0x12 or 0x5B or 0x5C or >= 0xA0 and <= 0xA5) return;
        HotKey? combo = null;
        if (key == 0x1B) { }
        else if (key is 0x2E or 0x08) combo = new HotKey();
        else
        {
            uint mods = 0;
            var parts = new List<string>();
            var held = Keyboard.Modifiers;
            if (held.HasFlag(ModifierKeys.Control)) { mods |= 2; parts.Add("Ctrl"); }
            if (held.HasFlag(ModifierKeys.Alt)) { mods |= 1; parts.Add("Alt"); }
            if (held.HasFlag(ModifierKeys.Shift)) { mods |= 4; parts.Add("Shift"); }
            if (Keyboard.IsKeyDown(Key.LWin) || Keyboard.IsKeyDown(Key.RWin)) { mods |= 8; parts.Add("Win"); }
            bool function = key >= 0x70 && key <= 0x87;
            var name = KeyName(key);
            if (name == null || ((mods & ~4u) == 0 && !function)) return;
            parts.Add(name);
            combo = new HotKey { Key = key, Modifiers = mods, Title = string.Join("+", parts) };
        }
        recording = false;
        if (combo != null)
        {
            var reply = await A.SetHotKey(combo);
            if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The setting was not changed"), reply.Error!);
        }
        ShowHotKey();
    }

    /// The name of a key as the shortcut is written, by its virtual-key code.
    static string? KeyName(uint key)
    {
        if (key >= 0x41 && key <= 0x5A) return ((char)key).ToString();
        if (key >= 0x30 && key <= 0x39) return ((char)key).ToString();
        if (key >= 0x70 && key <= 0x87) return "F" + (key - 0x70 + 1);
        return key switch
        {
            0x20 => "Space",
            0x0D => "Enter",
            0x09 => "Tab",
            0x24 => "Home",
            0x23 => "End",
            0x2D => "Insert",
            0x21 => "PageUp",
            0x22 => "PageDown",
            0x26 => "↑",
            0x28 => "↓",
            0x25 => "←",
            0x27 => "→",
            _ => null,
        };
    }

    async void SaveBackup()
    {
        if (Files.PickSave(window, "Flint backup", "JSON", ".json") is not { } path) return;
        var reply = await A.Do(new Request { Op = "backupWrite", Name = path }, quiet: true);
        if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The backup was not saved"), reply.Error!);
    }

    async void RestoreBackup()
    {
        if (Files.PickOpen(window, ".json") is not { } path) return;
        if (!await Ui.Ask(L.T("Restore from a Backup…"),
            L.T("Everything set up now — servers, subscriptions, policies, settings — is replaced by what the backup holds."), L.T("Restore"))) return;
        var reply = await A.Do(new Request { Op = "backupRead", Name = path }, quiet: true);
        if (!string.IsNullOrEmpty(reply.Error)) await Ui.Say(L.T("The backup was not restored"), reply.Error!);
    }
}
