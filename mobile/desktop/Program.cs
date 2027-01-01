using System.Net.NetworkInformation;
using System.Reflection;
using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;
using Clock = System.Windows.Forms.Timer;

internal static class Program {
    [STAThread]
    static void Main(){
        ApplicationConfiguration.Initialize();
        var dir=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"ReDawnGate");
        try {
            Directory.CreateDirectory(dir);
            using var window=new GateWindow(dir);
            Application.Run(window);
        }catch(Exception ex){
            MessageBox.Show("无法启动 ReDawn Gate，请检查运行环境和本地文件。\n"+ex.Message,"ReDawn Gate");
        }
    }
}

internal sealed partial class GateWindow : Form {
    readonly LocalUi ui=new();
    readonly WebView2 settings=new(){Dock=DockStyle.Fill,DefaultBackgroundColor=Color.FromArgb(243,246,251)};
    readonly WebView2 gate=new(){Dock=DockStyle.Fill,DefaultBackgroundColor=Color.FromArgb(247,247,250)};
    readonly Panel stage=new(){Dock=DockStyle.Fill,Visible=false};
    readonly Panel bar=new(){Dock=DockStyle.Top,Height=50,BackColor=Color.White};
    readonly Button banner=new(){FlatStyle=FlatStyle.Flat,Dock=DockStyle.Top,Visible=false,Height=36,
        BackColor=Color.FromArgb(255,239,212),ForeColor=Color.FromArgb(133,73,25)};
    readonly Clock timer=new(),status=new(){Interval=2000};
    readonly string dir,config,media=LocalUi.Read("media.js"),actions=LocalUi.Read("shortcuts.js");
    readonly Profile defaults;
    readonly Label line;
    readonly Button admin;
    record Saved(Profile profile,bool trusted);
    record DisplayState(string media,string device,bool busy,string hint,bool admin);
    Choice choice=new();
    Profile profile;
    string origin="",lane="",hint="",device="",pendingAction="";
    Wire.Result? pending;
    bool trusted,home=true,ready,reading,busy,forceRelay,full,closing,attached;
    int epoch,document;
    ulong navigation;
    Rectangle normalBounds;
    FormWindowState normalState;
    static string Meta(string key)=>Assembly.GetExecutingAssembly().GetCustomAttributes<AssemblyMetadataAttribute>()
        .First(m=>m.Key==key).Value??"";
    static string Json(object o)=>JsonSerializer.Serialize(o);

    internal GateWindow(string directory){
        dir=directory;
        config=Path.Combine(dir,"connection.json");
        defaults=new Profile(Meta("lan"),Meta("relay")).Validate();
        profile=defaults;
        try {
            var saved=JsonSerializer.Deserialize<Saved>(File.ReadAllText(config))!;
            profile=saved.profile.Validate(); trusted=saved.trusted;
        }catch(Exception){profile=defaults;trusted=false;}
        Text="ReDawn Gate";
        Icon=Icon.ExtractAssociatedIcon(Application.ExecutablePath);
        StartPosition=FormStartPosition.CenterScreen;
        MinimumSize=new Size(780,500);
        Font=new Font("Microsoft YaHei UI",9.5f);
        AutoScaleMode=AutoScaleMode.Dpi;
        AutoScaleDimensions=new SizeF(96,96);
        ClientSize=new Size(1240,760);
        BackColor=Color.FromArgb(243,246,251);
        var tools=new FlowLayoutPanel(){Dock=DockStyle.Fill,WrapContents=false,Padding=new Padding(8,5,0,0)};
        Button Tool(string title,Action action,int width=78){
            var b=new Button{Text=title,Width=width,Height=36,FlatStyle=FlatStyle.Flat,
                Margin=new Padding(2,0,2,0),Cursor=Cursors.Hand,ForeColor=Color.FromArgb(40,66,111)};
            b.FlatAppearance.BorderSize=0;
            b.FlatAppearance.MouseOverBackColor=Color.FromArgb(233,240,255);
            b.Click+=(_,_)=>action();
            tools.Controls.Add(b);
            return b;
        }
        var brand=Tool("ReDawn Gate",()=>Home(),145);
        brand.Font=new Font("Segoe UI",12,FontStyle.Bold);
        brand.ForeColor=Color.FromArgb(36,93,233);
        Tool("设备",()=>Jump("devices"));
        Tool("ALAS",()=>Jump("alas"));
        admin=Tool("后台",()=>Jump("admin"));admin.Visible=false;
        Tool("连接",()=>Home());
        Tool("全屏  F11",()=>Fullscreen(!full),98);
        line=new Label{Dock=DockStyle.Right,TextAlign=ContentAlignment.MiddleRight,Width=215,
            Padding=new Padding(0,0,16,0),ForeColor=Color.FromArgb(38,100,83),Cursor=Cursors.Hand};
        line.Click+=(_,_)=>Home();
        bar.Controls.Add(tools);bar.Controls.Add(line);
        banner.FlatAppearance.BorderSize=0;
        banner.Click+=(_,_)=>{if(pending!=null)Switch(pending);else Home();};
        stage.Controls.Add(gate);stage.Controls.Add(banner);stage.Controls.Add(bar);
        Controls.Add(stage);Controls.Add(settings);
        timer.Tick+=(_,_)=>{timer.Stop();if(!home)Probe(profile,false,false);};
        status.Tick+=(_,_)=>ReadState();
        Shown+=(_,_)=>InitializeViews();
        Resize+=(_,_)=>{
            if(WindowState==FormWindowState.Minimized){timer.Stop();status.Stop();HideStreams();}
            else if(!home && !closing){Schedule(450);status.Start();}
        };
        FormClosed+=(_,_)=>{
            closing=true;epoch++;
            if(attached)NetworkChange.NetworkAddressChanged-=NetworkChanged;
            timer.Dispose();status.Dispose();ui.Dispose();
        };
    }
    async void InitializeViews(){
        try {
            var env=await CoreWebView2Environment.CreateAsync(null,Path.Combine(dir,"WebView"));
            if(closing)return;
            await settings.EnsureCoreWebView2Async(env);
            await gate.EnsureCoreWebView2Async(env);
            if(closing)return;
            var core=gate.CoreWebView2;
            var setup=settings.CoreWebView2;
            foreach(var view in new[]{setup,core}){
                view.Settings.IsPasswordAutosaveEnabled=false;
                view.Settings.IsGeneralAutofillEnabled=false;
                view.Settings.IsStatusBarEnabled=false;
                view.Settings.AreHostObjectsAllowed=false;
                view.Settings.AreDevToolsEnabled=false;
                view.Settings.AreDefaultContextMenusEnabled=false;
                view.Settings.IsWebMessageEnabled=view==setup;
                view.PermissionRequested+=(_,e)=>e.State=CoreWebView2PermissionState.Deny;
                view.NewWindowRequested+=(_,e)=>{
                    e.Handled=true;
                    if(view==core && Wire.Same(origin,e.Uri))BeginInvoke(new Action(()=>core.Navigate(e.Uri)));
                };
            }
            setup.NavigationStarting+=(_,e)=>{if(e.Uri!="about:blank"&&!e.Uri.StartsWith("data:text/html"))e.Cancel=true;};
            setup.WebMessageReceived+=SettingsMessage;
            setup.NavigationCompleted+=async (_,e)=>{
                if(!e.IsSuccess||closing)return;
                await SettingsJs("window.submitToApp=(action,data)=>window.chrome.webview.postMessage({action,data});void 0");
                await Setup();
                if(!closing)Probe(profile,trusted && profile.auto,!(trusted && profile.auto));
            };
            core.AddWebResourceRequestedFilter("*",CoreWebView2WebResourceContext.All,CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested+=(_,e)=>ui.Serve(env,e,origin,forceRelay);
            core.NavigationStarting+=(_,e)=>{
                if(origin=="" && e.Uri=="about:blank")return;
                if(!Wire.Same(origin,e.Uri)){e.Cancel=true;return;}
                navigation=e.NavigationId;ready=false;admin.Visible=false;document++;
            };
            core.NavigationCompleted+=async (_,e)=>{
                if(closing || e.NavigationId!=navigation || !Wire.Same(origin,core.Source))return;
                if(!e.IsSuccess){
                    if(e.WebErrorStatus==CoreWebView2WebErrorStatus.OperationCanceled)return;
                    // A location.replace triggered by an expired session may abort the original navigation.
                    var id=e.NavigationId;
                    await Task.Delay(600);
                    if(!closing && id==navigation && !ready && !home)
                        Home("加载失败，请检查网络和证书后重新连接。");
                    return;
                }
                ready=true;ReadState();
            };
            core.ContainsFullScreenElementChanged+=(_,_)=>Fullscreen(core.ContainsFullScreenElement);
            gate.KeyDown+=(_,e)=>{if(e.KeyCode==Keys.F11 || full && e.KeyCode==Keys.Escape){
                e.Handled=true;Fullscreen(!full);
            }};
            attached=true;NetworkChange.NetworkAddressChanged+=NetworkChanged;
            settings.NavigateToString(LocalUi.Read("home.html"));
        } catch (Exception ex) {
            if(closing)return;
            MessageBox.Show(this,"无法启动内置工作台。请检查 Microsoft Edge WebView2 运行时。\n"+ex.Message,Text);
            Close();
        }
    }
    async Task SettingsJs(string code){
        if(closing)return;
        try{await settings.ExecuteScriptAsync(code);}catch(Exception) when (closing || settings.IsDisposed){}
    }
    async Task<string> Eval(string code){
        if(closing||!ready||!Wire.Same(origin,gate.CoreWebView2.Source))return "";
        try{return await gate.ExecuteScriptAsync(code);}catch(Exception){return "";}
    }
    Task Setup(){
        var d=profile.Display();
        return SettingsJs("window.setup("+Json(new {d.lan,d.relay,d.mode,d.auto,desktop=true,
            defaults=defaults.Display(),saved=trusted,back=origin!=""&&ready})+")");
    }
    Task Report(object data)=>SettingsJs("window.showResult("+Json(data)+")");
    void Save(){
        var file=config+".tmp";
        File.WriteAllText(file,Json(new Saved(profile,trusted)));
        File.Move(file,config,true);
    }
    async void SettingsMessage(object? sender,CoreWebView2WebMessageReceivedEventArgs e){
        if(!home || closing || e.Source!="about:blank" || e.WebMessageAsJson.Length>6000)return;
        try {
            using var doc=JsonDocument.Parse(e.WebMessageAsJson);
            var action=doc.RootElement.GetProperty("action").GetString();
            if(action=="back"){if(ready&&origin!="")ShowStage();return;}
            if(action=="forget"){
                if(MessageBox.Show(this,"清除本机所有 Gate 登录状态？服务器上的任务会继续运行。",Text,
                    MessageBoxButtons.OKCancel,MessageBoxIcon.Question)!=DialogResult.OK)return;
                epoch++;trusted=false;Save();hint=origin=device=pendingAction="";
                ready=false;admin.Visible=false;
                gate.CoreWebView2.Stop();
                gate.CoreWebView2.CookieManager.DeleteAllCookies();
                gate.NavigateToString("<!doctype html><title>ReDawn Gate</title>");
                await Setup();Probe(profile,false,true);return;
            }
            if(action is not ("test" or "connect"))return;
            var p=doc.RootElement.GetProperty("data").Deserialize<Profile>()!.Validate();
            if(action=="test"){Probe(p,false,true);return;}
            var changed=p.lan!=profile.lan||p.relay!=profile.relay||p.mode!=profile.mode;
            if(p.UsesHttp&&(changed||!trusted)&&MessageBox.Show(this,
                "HTTP 不加密登录信息、会话和画面。请确认这是你的 Gate，并只在可信网络使用。是否继续？",
                "确认使用 HTTP 入口",MessageBoxButtons.YesNo,MessageBoxIcon.Warning,MessageBoxDefaultButton.Button2)!=DialogResult.Yes)return;
            if(changed){hint=device="";choice=new Choice();}
            profile=p;trusted=true;Save();Probe(p,true,false);
        }catch(IOException){await Report(new{error="保存失败，请检查本机存储空间和文件权限。"});}
        catch(Exception){await Report(new{error="请检查连接地址。内网填私网 IPv4 或 .local 名称，两条线路须用不同主机。"});}
    }
    async void Home(string error=""){
        if(closing || settings.CoreWebView2==null)return;
        if(!home)HideStreams();
        epoch++;home=true;timer.Stop();status.Stop();Fullscreen(false);
        settings.Visible=true;stage.Visible=false;settings.BringToFront();
        await Setup();
        if(error!="")await Report(new{error});
        else if(home)Probe(profile,false,true);
    }
    void ShowStage(){
        epoch++;home=false;settings.Visible=false;
        stage.Visible=true;stage.BringToFront();gate.Focus();
        status.Start();Schedule(24000);
    }
    void NetworkChanged(object? sender,EventArgs e){
        if(!IsHandleCreated || closing)return;
        try { BeginInvoke(new Action(()=>{if(!home){epoch++;Schedule(650);nextLearn=0;}})); }
        catch(InvalidOperationException){}
    }
    void Schedule(int delay){
        timer.Stop();
        if(!home&&!closing&&WindowState!=FormWindowState.Minimized){timer.Interval=delay;timer.Start();}
    }
    void Warn(string text,Wire.Result? next=null){pending=next;banner.Text=text;banner.Visible=true;}
    async void Probe(Profile p,bool open,bool test){
        if(closing)return;
        int id=++epoch;
        try{
            if(home)await Report(new{pending=true,lan="pending",relay="pending"});
            var result=await Wire.Probe(p,profile==p?hint:"",test);
            if(closing||id!=epoch)return;
            if(home)await Report(result);
            if(test||closing||id!=epoch)return;
            if(open)choice=new Choice();
            if(choice.Next(result.route)!=result.route){Schedule(1200);return;}
            if(result.route==""){
                if(home)await Report(new{error="暂时无法连接，请检查网络和地址后重试。"});
                else {Warn("网络暂不可用，正在重试 · 点击检查线路");Schedule(5500);}
                return;
            }
            if(!open && busy && result.address!=origin){
                Warn("已找到可用线路，保存当前编辑后点击切换",result);
                Schedule(15000);return;
            }
            Switch(result);
        }catch(Exception){
            if(id!=epoch||closing)return;
            if(home)await Report(new{error="连接检测失败，请检查地址、网络和本机存储权限。"});
            else Schedule(6500);
        }
    }
    void Switch(Wire.Result r){
        if(r.route=="lan" && profile.lan!=r.address){
            profile=profile with {lan=r.address};
            try{Save();}catch(IOException){}
        }
        bool refresh=origin!=r.address||forceRelay!=(profile.mode=="relay")||!ready;
        pending=null;banner.Visible=false;
        lane=r.route;
        if(home)ShowStage();
        if(refresh){
            ready=false;document++;busy=false;admin.Visible=false;
            origin=r.address;forceRelay=profile.mode=="relay";
            nextLearn=0;laneText("");
            gate.CoreWebView2.Navigate(origin+"/mirror"+(device!=""?"?device="+Uri.EscapeDataString(device):""));
            device="";
        }
        Schedule(25000);
    }
    void laneText(string stream){
        string title=lane=="lan"?"局域网直连":"远程连接";
        line.Text=title+(stream switch{"p2p"=>"  ·  P2P 视频","ws"=>"  ·  WS 视频","rtc"=>"  ·  WebRTC","turn"=>"  ·  中继视频",_=>""});
    }
    long nextLearn;
    async void ReadState(){
        if(closing||home||!ready||reading)return;
        reading=true;
        int stamp=document;
        try{
            var path=new Uri(gate.CoreWebView2.Source).AbsolutePath;
            bool bench=path is "/mirror" or "/" or "/gate/";
            bool learn=bench && profile.mode=="auto" && Environment.TickCount64>=nextLearn;
            if(learn)nextLearn=Environment.TickCount64+(nextLearn==0?4500:60000);
            string json=await Eval(media+"("+Json(forceRelay)+","+Json(learn)+")");
            if(stamp!=document||closing||home||!ready||json.Length==0)return;
            var d=JsonSerializer.Deserialize<DisplayState>(json);
            if(d==null)return;
            admin.Visible=d.admin;busy=d.busy;laneText(d.media);
            if(bench)device=Regex.IsMatch(d.device,@"^[a-zA-Z0-9_.:-]{1,128}$")?d.device:"";
            if(pending!=null&&!busy){pending=null;Schedule(100);}
            if(profile.mode=="auto"&&d.hint!=hint&&Wire.Learned(profile.lan,d.hint)!=""){
                hint=d.hint;Schedule(180);
            }
            if(bench&&pendingAction!=""){
                var result=await Eval(actions+"("+Json(pendingAction)+")");
                if(result=="\"ok\""||result=="\"hidden\"")pendingAction="";
            }
        }catch(JsonException){}finally{reading=false;}
    }
    async void Jump(string action){
        if(!ready||home||closing)return;
        if(action=="admin"){
            pendingAction="";
            if(admin.Visible)gate.CoreWebView2.Navigate(origin+"/admin");
            return;
        }
        pendingAction=action;
        var path=new Uri(gate.CoreWebView2.Source).AbsolutePath;
        if(path=="/login"){line.Text="请先登录";return;}
        if(path is not ("/mirror" or "/" or "/gate/")){
            gate.CoreWebView2.Navigate(origin+"/mirror");return;
        }
        var res=await Eval(actions+"("+Json(action)+")");
        if(res=="\"ok\""||res=="\"hidden\"")pendingAction="";
        if(res=="\"hidden\"")MessageBox.Show(this,"当前账号没有可见的 ALAS 实例，请检查授权或配置。",Text);
    }
    void HideStreams(){if(ready)_=Eval("document.dispatchEvent(new Event('redawn:hide'))");}
    void Fullscreen(bool value){
        if(full==value)return;
        full=value;
        if(value){
            normalState=WindowState;
            normalBounds=WindowState==FormWindowState.Normal?Bounds:RestoreBounds;
            var screen=Screen.FromControl(this).Bounds;
            WindowState=FormWindowState.Normal;FormBorderStyle=FormBorderStyle.None;Bounds=screen;
        }else{
            FormBorderStyle=FormBorderStyle.Sizable;Bounds=normalBounds;WindowState=normalState;
        }
        bar.Visible=!full;
    }
    protected override bool ProcessCmdKey(ref Message message,Keys key){
        if(!home && (key==Keys.F11 || (full&&key==Keys.Escape))){Fullscreen(!full);return true;}
        return base.ProcessCmdKey(ref message,key);
    }
}
