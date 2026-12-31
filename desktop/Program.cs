using System;
using System.Diagnostics;
using System.IO;
using System.Net.Http;
using System.Reflection;
using System.Text;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Markup;
using System.Windows.Media;
using System.Windows.Threading;
using System.Web.Script.Serialization;
using Microsoft.Web.WebView2.Wpf;
using Microsoft.Web.WebView2.Core;
using Forms = System.Windows.Forms;
using Drawing = System.Drawing;
using System.Security.Cryptography;

#if UNIFIED
[assembly: AssemblyTitle("Fn统一网关")]
[assembly: AssemblyProduct("Fn统一网关")]
[assembly: AssemblyCompany("Rain")]
[assembly: AssemblyDescription("通过 FN Connect 访问和分享本机 HTTP 与 TCP 服务")]
[assembly: AssemblyFileVersion(FnGit.BuildInfo.FileVersion)]
[assembly: AssemblyInformationalVersion(FnGit.BuildInfo.GatewayVersion)]
#endif

namespace FnGit {
 internal class Program {
#if UNIFIED
  internal const string GatewayVersion=BuildInfo.GatewayVersion;
#else
  internal const string GatewayVersion="0.4.4-3";
#endif
#if UNIFIED
  internal static readonly bool Unified=true;
#else
  internal static readonly bool Unified=false;
#endif
  internal static string BasePath{get{return Unified?"/app/fngateway":"/app/fngitlink";}}
  internal static string Product{get{return Unified?"FnGateway":"FnGitLink";}}
  internal static string Home = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),Product);
  internal static string Bin;
  internal static byte[] Resource(string name) {
   using(var stream=Assembly.GetExecutingAssembly().GetManifestResourceStream(name))
   using(var memory=new MemoryStream()){if(stream==null)throw new IOException(name);stream.CopyTo(memory);return memory.ToArray();}
  }
  static string Digest(byte[] data){using(var sha=SHA256.Create())return BitConverter.ToString(sha.ComputeHash(data)).Replace("-","");}
  static void Install(string name,byte[] bytes){
   string file=Path.Combine(Bin,name);
   if(File.Exists(file)&&Digest(File.ReadAllBytes(file))==Digest(bytes))return;
   if(File.Exists(file))throw new IOException("本机组件校验失败，已停止启动。");
   var temp=file+"."+Guid.NewGuid().ToString("N");File.WriteAllBytes(temp,bytes);
   try{File.Move(temp,file);}finally{if(File.Exists(temp))File.Delete(temp);}
  }
  [STAThread] public static int Main(string[] args) {
   int updateIndex=Array.IndexOf(args,"-update-apply");
   if(updateIndex>=0)return UpdateApplier.Run(updateIndex+1<args.Length?args[updateIndex+1]:null);
   bool check=Array.IndexOf(args,"-selftest")>=0;
   try {
    int port=Unified?19560:19540;int ix=Array.IndexOf(args,"-port");
    if(ix>=0&&(ix+1>=args.Length||!int.TryParse(args[ix+1],out port)||port<1||port>65535))throw new Exception("请指定有效的本机端口。");
    if(check)Home=Path.Combine(Path.GetTempPath(),"fngit-ui-"+Guid.NewGuid().ToString("N"));
    var engine=Resource("engine.exe");
    Bin=Path.Combine(Home,"bin",Digest(engine).Substring(0,20));
    Directory.CreateDirectory(Bin);Install("engine.exe",engine);Install("WebView2Loader.dll",Resource("WebView2Loader.dll"));
    AppDomain.CurrentDomain.AssemblyResolve+=(s,e)=>{
     var n=new AssemblyName(e.Name).Name;
     return n=="Microsoft.Web.WebView2.Core"||n=="Microsoft.Web.WebView2.Wpf"?Assembly.Load(Resource(n+".dll")):null;
    };
    var app=new Application{ShutdownMode=ShutdownMode.OnExplicitShutdown};
    var ui=new Desktop(port){silent=!check && Array.IndexOf(args,"-autostart")>=0 && Array.IndexOf(args,"-tray")>=0};
    try{return ui.Run(app,check);}finally{ui.Cleanup();}
   }catch(Exception ex){
    if(check)Console.Error.WriteLine(ex.ToString());
    else MessageBox.Show(ex.GetBaseException().Message,"Fn统一网关",MessageBoxButton.OK,MessageBoxImage.Error);
    return 1;
   }
  }
 }
 public class Repo {public string Name,State,Default,Description,ObjectFormat,Owner,Role;public bool Busy,Shared;}
 public class ReleaseGroup {public string Tag {get;set;}public ReleaseFile[] Files {get;set;}}
 public class ReleaseFile {public string Name {get;set;}public string SHA256 {get;set;}public long Size {get;set;} public long Saved {get;set;}
  public string Status {get;set;}
  public string Display {get{return (Status??(Saved>0?"可续传 "+(Saved*100/Math.Max(1,Size))+"%":"待下载"))+"    ·    "+Name+"    ·    "+(Size/1048576.0).ToString("0.##")+" MiB";}}}
 public class Reply {
  public ReleaseGroup[] Releases;
  public DownloadRow[] Tasks;
  public string Session,Report;
  public long Cache;
  public int Limit;
  public bool Auto;
  public string Origin,Redirect,Mode,Key,uid,backend;
  public bool Online,Ready,Rules,IdentityChanged;
  public int Suggested,ExtensionCount;
  public bool ExtensionError;
  public string Warning;
  public Forward[] Forwards,Inactive;
  public GatewayDevice[] Devices;
  public string DeviceName,Username,AccountID,Profile;
  public Permission[] Outgoing;
  public int Port,Rate;
  public long Requests,Generation;
  public Repo[] repositories;
  public UpdateState Update;
 }
 internal partial class Desktop {
  Window main,session,login,manager;
  Forms.NotifyIcon tray;
  Process engine;
  readonly HttpClient http=new HttpClient(new HttpClientHandler{UseProxy=false,AllowAutoRedirect=false}){Timeout=TimeSpan.FromSeconds(20)};
  readonly JavaScriptSerializer json=new JavaScriptSerializer{MaxJsonLength=33554432};
  readonly DispatcherTimer timer=new DispatcherTimer{Interval=TimeSpan.FromSeconds(2)};
  readonly int port;
  readonly string origin;
  Reply state=new Reply();
  bool quitting,busy,cloning;
  internal bool silent;
  bool testing,updating;
  string testRun;
  const string RunKey=@"Software\Microsoft\Windows\CurrentVersion\Run";
  string AutoName{get{return Program.Product+"-"+port;}}
  string AutoCommand(bool quiet){return "\""+Assembly.GetExecutingAssembly().Location+"\" -port "+port+" -autostart"+(quiet?" -tray":"");}
  string GetLaunch(){
   if(testing)return testRun;
   using(var key=Microsoft.Win32.Registry.CurrentUser.OpenSubKey(RunKey,false)){
    return key==null?null:key.GetValue(AutoName) as string;
   }
  }
  void SetLaunch(string value){
   if(testing){testRun=value;return;}
   if(value!=null && value.Length>259)throw new Exception("程序路径太长，请移至较短的固定路径再开启。");
   using(var key=Microsoft.Win32.Registry.CurrentUser.CreateSubKey(RunKey)){
    if(value==null)key.DeleteValue(AutoName,false);
    else key.SetValue(AutoName,value,Microsoft.Win32.RegistryValueKind.String);
   }
  }
  string StartupChoice{get{return Path.Combine(Program.Home,AutoName+".startup");}}
  void EnableFirstLaunch(){
   if(!Program.Unified||File.Exists(StartupChoice))return;
   try{
    string previous=GetLaunch();
    bool quiet=String.IsNullOrEmpty(previous)||previous.EndsWith(" -tray",StringComparison.Ordinal);
    SetLaunch(AutoCommand(quiet));
    File.WriteAllText(StartupChoice,"configured");
    StartupOptions(false);
   }catch(Exception){Label("Message").Text="开机启动未设置成功，请在偏好设置中检查。";}
  }
  void StartupOptions(bool save){
   if(updating)return;
   updating=true;
   var toggle=Find<CheckBox>("AutoStart");var mode=Find<ComboBox>("StartMode");
   try{
    if(save){
     if(Program.Unified)File.WriteAllText(StartupChoice,"configured");
     SetLaunch(toggle.IsChecked==true?AutoCommand(mode.SelectedIndex==1):null);
    }
    string cmd=GetLaunch();
    toggle.IsChecked=!String.IsNullOrEmpty(cmd);
    mode.IsEnabled=toggle.IsChecked==true;
    if(mode.IsEnabled)mode.SelectedIndex=cmd.EndsWith(" -tray",StringComparison.Ordinal)?1:0;
    Label("StartupTip").Text=!mode.IsEnabled?"已关闭。手动打开程序时始终显示主界面。":
     cmd!=AutoCommand(mode.SelectedIndex==1)?"自启动指向另一个位置。请关闭再开启以使用此版本。":
     mode.SelectedIndex==1?"登录后在托盘运行。双击图标可显示窗口，登录过期时请打开设备连接。":"登录后打开主界面。关闭窗口可继续在托盘运行。";
   }catch(Exception ex){
    if(save){updating=false;StartupOptions(false);}
    else toggle.IsEnabled=mode.IsEnabled=false;
    Label("StartupTip").Text="无法修改开机启动项。"+ex.GetBaseException().Message;
   }finally{updating=false;}
  }
  Task polling;
  string entry="",device="";
  string profileFile{get{return Path.Combine(LoginHome,"autoconnect.txt");}}
  string catalogUser="",lastDir="";
  T Find<T>(string name) where T:FrameworkElement{return (T)((portView==null?null:portView.FindName(name))??main.FindName(name));}
  Button B(string n){return Find<Button>(n);}
  TextBox Box(string n){return Find<TextBox>(n);}
  TextBlock Label(string n){return Find<TextBlock>(n);}
  ComboBox Projects{get{return Find<ComboBox>("Projects");}}
  void Visible(string n,bool yes){Find<FrameworkElement>(n).Visibility=yes?Visibility.Visible:Visibility.Collapsed;}
  Brush Color(string hex){return (Brush)new BrushConverter().ConvertFromString(hex);}
  public Desktop(int p){port=p;origin="http://127.0.0.1:"+port;}
  void StartEngine(){
   var startInfo=new ProcessStartInfo(Path.Combine(Program.Bin,"engine.exe"),"-desktop "+(Program.Unified?"-gateway ":"")+"-port "+port){
    UseShellExecute=false,CreateNoWindow=true,RedirectStandardInput=true,RedirectStandardOutput=true,WorkingDirectory=Program.Bin
   };
   startInfo.EnvironmentVariables["FNGIT_CONFIG_HOME"]=Program.Home;
   engine=Process.Start(startInfo);
   var ready=engine.StandardOutput.ReadLineAsync();
   if(!ready.Wait(8000)||ready.Result==null||!ready.Result.StartsWith("READY ")) throw new Exception("无法启动本机服务。请先退出占用 "+port+" 的旧助手，或用 -port 参数指定另一个端口。");
   http.DefaultRequestHeaders.Add("X-FnGit-Desktop",ready.Result.Substring(6));
   http.DefaultRequestHeaders.Add("X-FnGit-UI","1");http.DefaultRequestHeaders.Add("Origin",origin);
  }
  async Task<Reply> Api(object command){
   using(var content=new StringContent(json.Serialize(command),Encoding.UTF8,"application/json"))
   using(var res=await http.PostAsync(origin+"/api",content)){
    string text=await res.Content.ReadAsStringAsync();
    if(!res.IsSuccessStatusCode)throw new Exception(text.Trim());
    return json.Deserialize<Reply>(text);
   }
  }
  void Select(string k){
   foreach(string item in new[]{"Connection","Git","Tasks","Map","Diagnostics","Settings"}){
    Visible(item+"Page",item==k);B(item+"Nav").Background=Color(k==item?"#EAF1FF":"#FFFFFF");B(item+"Nav").Foreground=Color(k==item?"#245BE4":"#495D77");
   }
   Label("Title").Text=k=="Connection"?"设备连接":k=="Git"?"Git 仓库":k=="Tasks"?"下载任务":k=="Map"?(Program.Unified?"端口转发":"HTTP 转发"):k=="Diagnostics"?"连接诊断":"偏好设置";
   Label("Message").Text="";
  }
  void Render(Reply s){
   bool changed=s.Online!=state.Online||s.Generation!=state.Generation;
   if(changed){
    Label("Report").Text="连接状态已变化，请重新检查。";
    B("CopyReport").IsEnabled=false;
    if(Find<StackPanel>("TasksPage").Visibility==Visibility.Visible)ShowTasks(new Reply());
   }
   if(s.Rate!=state.Rate||String.IsNullOrEmpty(Label("RateHint").Text))Box("Rate").Text=s.Rate.ToString();
   Label("RateHint").Text=(s.Rate>0?"当前上限 "+s.Rate+" KiB/s":"当前不限速")+(Program.Unified?"  ·  只影响本机当前网关。":"  ·  本端口生效。全站限速请在飞牛端设置。");
   bool ready=s.Ready&&(!state.Ready||changed);
   state=s;
   if(s.Online&&Program.Unified){attempts=0;nextRecovery=DateTime.MinValue;}
   if(changed&&Program.Unified)Box("PortSearch").Clear();
   if(s.IdentityChanged)CloseSession();
   if(s.Online||s.IdentityChanged)needsLogin=null;
   bool expired=needsLogin!=null;
   if(Program.Unified)B("OpenSession").Content=expired&&login!=null?"打开登录页":"查看连接";
   Label("Status").Text=s.IdentityChanged?"●   账号已变化":expired?"●   需登录":s.Online?"●   已连接  ·  "+(Program.Unified?(s.Username??"飞牛"):new Uri(s.Origin).Authority):session!=null?"●   等待连接":"●   未连接";
   Label("Status").Foreground=Color(s.Online?"#006B50":"#495F76");
   Find<Border>("Badge").Background=Color(s.Online?"#D5F5E9":"#E5EAF1");
   if(tray!=null)tray.Text=s.IdentityChanged?"Fn统一网关 · 请确认账号":expired?"Fn统一网关 · 需重新登录":s.Online?"Fn统一网关 · 已连接":session!=null?"Fn统一网关 · 等待重连":"Fn统一网关 · 未连接";
   if(Program.Unified){
    B("ManagePorts").IsEnabled=s.Online;
    if(!testing&&changed&&s.Online&&Find<StackPanel>("ConnectionPage").Visibility==Visibility.Visible)Select("Map");
   }
   RenderForwards(s);
   Visible("RetrySession",!s.IdentityChanged&&session!=null&&!s.Online&&login==null);
   B("RetrySession").IsEnabled=!cloning;
   Visible("CompleteLogin",login!=null&&!expired);
   Visible("Disconnect",pinnedUID!=""||s.IdentityChanged||s.Online||session!=null||login!=null);
   Visible("OpenSession",!s.IdentityChanged&&(login!=null||session!=null&&!expired));
   B("Refresh").IsEnabled=s.Online;B("Browse").IsEnabled=s.Online;
   Box("Address").IsReadOnly=s.IdentityChanged||s.Online||session!=null||login!=null;
   Visible("Connect",!s.IdentityChanged&&!s.Online&&session==null&&login==null);
   B("Disconnect").IsEnabled=B("Forget").IsEnabled=!cloning;
   if((Program.Unified?ready:changed&&s.Online)&&!String.IsNullOrEmpty(entry)){
    EnableFirstLaunch();
    try{Remember(s);}
    catch(Exception){Label("Message").Text="无法保存设备地址，下次需重新输入。";}
   }
   if(changed||!s.Online){
    if(!Program.Unified)ResetCatalog();
    if(changed&&s.Online&&session!=null)session.Hide();
    if(s.IdentityChanged){
     Label("SessionTip").Text=s.Warning;
    }else if(expired){
     Label("SessionTip").Text=login!=null?"尚未登录或登录已失效。请打开登录页，登录后将自动连接。":"飞牛登录已失效。请点击「重新连接」并在飞牛页面登录。";
    }else Label("SessionTip").Text=s.Online?"连接成功。重启后自动连接此设备和账号。点击「断开连接」可停止自动恢复。":session!=null?"正在自动恢复飞牛连接，已启用的端口将在连接后恢复。":login!=null?"请在飞牛窗口完成登录，助手会自动连接。登录过期时需重新验证。":"仅在可信局域网使用明文 HTTP。登录由内置飞牛页面完成。";
   }
   if(Program.Unified)RenderUpdate(s);
  }
  async Task Guard(Func<Task> task){
   if(quitting)return;
   if(busy){Label("Message").Text="正在处理上一项操作，请稍候。";return;}
   busy=true;
   try{if(polling!=null)await polling;if(!quitting)await task();}catch(Exception e){if(!quitting)Label("Message").Text=e.GetBaseException().Message;}
   finally{busy=false;}
  }
  void On(string key,Func<Task> task){B(key).Click+=async(s,e)=>{Label("Message").Text="";await Guard(task);};}
  void Show(){silent=false;main.Show();main.WindowState=WindowState.Normal;main.Activate();}
  void Quit(){
   if(cloning&&MessageBox.Show("仍在克隆项目，退出将中断下载。确定退出？","Fn统一网关",MessageBoxButton.YesNo)!=MessageBoxResult.Yes)return;
   quitting=true;Application.Current.Shutdown();
  }
  public void Cleanup(){
   quitting=true;timer.Stop();
   if(tray!=null){tray.Visible=false;tray.Dispose();}
   if(engine!=null){if(!engine.HasExited){engine.StandardInput.Close();if(!engine.WaitForExit(3500))engine.Kill();}engine.Dispose();}
   http.Dispose();
  }
  void Copy(string text){
   if(String.IsNullOrEmpty(text))return;
   try{Clipboard.SetText(text);Label("Message").Text="已复制到剪贴板。";}catch{Label("Message").Text="剪贴板暂不可用，请手动复制。";}
  }
  void RenderPreview(string view){
   if(Environment.GetEnvironmentVariable("FNGIT_RENDER_TEST")!="1")return;
   var grid=(Grid)main.Content;
   grid.Measure(new Size(914,610));grid.Arrange(new Rect(0,0,914,610));grid.UpdateLayout();
   var png=new System.Windows.Media.Imaging.PngBitmapEncoder();
   var image=new System.Windows.Media.Imaging.RenderTargetBitmap(914,610,96,96,PixelFormats.Pbgra32);
   var visual=new DrawingVisual();
   using(var dc=visual.RenderOpen()){
    dc.DrawRectangle(main.Background,null,new Rect(0,0,914,610));
    dc.DrawRectangle(new VisualBrush(grid),null,new Rect(0,0,914,610));
   }
   image.Render(visual);png.Frames.Add(System.Windows.Media.Imaging.BitmapFrame.Create(image));
   using(var output=File.Create(Path.Combine(AppDomain.CurrentDomain.BaseDirectory,(Program.Unified?"FnGateway-":"FnGit-")+view+".png")))png.Save(output);
  }
  async Task Poll(){
   try{
    var previous=state;
    if(PendingLinks(state)&&DateTime.UtcNow>=refreshAfter){
     refreshAfter=DateTime.UtcNow.AddSeconds(30);
     Render(await Api(new{action="forward-list"}));
    }else if(state.Online&&(InForwards||Program.Unified&&Array.Exists(state.Forwards??new Forward[0],v=>v.MappedPort>0))&&++refreshTicks%3==0)await RefreshLinks();
    else Render(await Api(new{action="status"}));
    if(Find<StackPanel>("TasksPage").Visibility==Visibility.Visible)await ReadTasks();
    if(state.Online&&(previous.Generation!=state.Generation||!previous.Online)){
     if(Find<StackPanel>("GitPage").Visibility==Visibility.Visible)await Catalog();
     if(Find<StackPanel>("DiagnosticsPage").Visibility==Visibility.Visible)await Diagnose("");
    }
   }catch(Exception e){if(!quitting)Label("Message").Text=e.GetBaseException().Message;}
  }
  async Task Diagnose(string folder){
   Label("Report").Text="正在检查本机环境和飞牛通道…";
   B("CopyReport").IsEnabled=false;
   var result=await Api(new{action="diagnose",Folder=folder});
   Label("Report").Text=result.Report;
   B("CopyReport").IsEnabled=true;
  }
  void Wire(){
   On("DiagnosticsNav",async()=>{Select("Diagnostics");await Diagnose("");});
   On("Diagnose",()=>Diagnose(""));
   On("CheckMapping",async()=>{
    using(var picker=new Forms.FolderBrowserDialog{Description="选择本机 Git 仓库根目录",ShowNewFolderButton=false}){
     if(picker.ShowDialog()==Forms.DialogResult.OK)await Diagnose(picker.SelectedPath);
    }
   });
   B("CopyReport").Click+=(s,e)=>Copy(Label("Report").Text);
   if(Program.Unified){
    Visible("GitNav",false);Visible("TasksNav",false);Visible("CheckMapping",false);
    Box("Target").Clear();
    Label("MapCaption").Text="端口转发";
    Label("DesktopVersion").Text="独立版   /   "+Program.GatewayVersion;
    Label("MapHint").Text="填写 Windows 本机 HTTP 端口，共享该端口的所有路径。请保留服务自身的登录或密钥。";
    Label("DiagnosticHint").Text="检查本机网关和飞牛通道，查看延迟、收发速度和最近一次异常。";
    Label("RateTip").Text="本机 HTTP 下载共用限速，小响应与事件流优先。在连接详情中可单独限制每条规则。";

    On("ManagePorts",async()=>{if(state.Online)manager=await Web(manager,state.Origin+Program.BasePath+"/","飞牛端口转发",false);});
    WireUpdates();
   }else{WireTasks();HideUpdates();}
   B("ConnectionNav").Click+=(s,e)=>Select("Connection");
   B("SettingsNav").Click+=(s,e)=>{Select("Settings");StartupOptions(false);};
   Box("AppPath").Text=Assembly.GetExecutingAssembly().Location;
   StartupOptions(false);
   Find<CheckBox>("AutoStart").Click+=(s,e)=>StartupOptions(true);
   Find<ComboBox>("StartMode").SelectionChanged+=(s,e)=>StartupOptions(true);
   B("Narrow").Click+=(s,e)=>Box("Rate").Text="160";
   B("Unlimited").Click+=(s,e)=>Box("Rate").Text="0";
   On("SaveRate",async()=>{
    int rate;
    if(!int.TryParse(Box("Rate").Text,out rate)||rate!=0&&(rate<16||rate>1048576))throw new Exception("请输入 0 或 16 至 1048576 之间的整数");
    Render(await Api(new{action="bandwidth",Rate=rate}));
    Label("Message").Text="本机大文件下载限速已更新。";
   });
   if(Program.Unified)WirePorts();else WireForwards();
   B("GitNav").Click+=async(s,e)=>{Select("Git");if(state.Online)await Guard(Catalog);};
   On("Refresh",Catalog);
   Box("RepoFilter").TextChanged+=(s,e)=>FilterCatalog();
   Box("RepoFilter").KeyDown+=(s,e)=>{if(e.Key==System.Windows.Input.Key.Escape)Box("RepoFilter").Clear();};
   main.PreviewKeyDown+=(s,e)=>{
    if(e.Key==System.Windows.Input.Key.F&&System.Windows.Input.Keyboard.Modifiers==System.Windows.Input.ModifierKeys.Control&&Find<StackPanel>("GitPage").Visibility==Visibility.Visible){
     Box("RepoFilter").Focus();Box("RepoFilter").SelectAll();e.Handled=true;
    }
   };
   B("CopyRemote").Click+=(s,e)=>Copy(Label("Repository").Text);
   On("ViewRepo",async()=>{
    string n=Projects.SelectedItem as string;
    var item=SelectedRepo(n);
    if(item!=null&&state.Online)manager=await Web(manager,state.Origin+"/app/fngitlink/#name="+Uri.EscapeDataString(item.Name)+(item.Shared?"&owner="+item.Owner:""),n,false);
   });
   On("Connect",Connect);
   On("RetrySession",RetrySession);
   On("CompleteLogin",async()=>{
    if(login==null)return;
    if(needsLogin==login){ShowLoginWindow();return;}
    var uri=((WebView2)login.Content).Source;
    if(uri==null||uri.Host=="fnos.net"||uri.UserInfo!=""||uri.Scheme!="https"&&uri.Scheme!="http")throw new Exception("请先在飞牛页面打开你的设备并完成登录。");
    await ConnectDevice(uri.GetLeftPart(UriPartial.Authority));
   });
   On("Browse",async()=>{manager=await Web(manager,state.Origin+"/app/fngitlink/","仓库管理",false);});
   On("Disconnect",Disconnect);
   On("Forget",Forget);
   B("OpenSession").Click+=(s,e)=>ShowLoginWindow();
   Box("Address").KeyDown+=async(s,e)=>{if(e.Key==System.Windows.Input.Key.Enter&&!Box("Address").IsReadOnly)await Guard(Connect);};
   Projects.SelectionChanged+=(s,e)=>UpdateCommand();
   B("Copy").Click+=(s,e)=>Copy(Box("Command").Text);
   B("ReleaseFiles").Click+=async(s,e)=>{try{await PickRelease();}catch(Exception ex){Label("GitTip").Text=ex.GetBaseException().Message;}};
   B("Clone").Click+=async(s,e)=>{try{await Clone();}catch(Exception ex){Label("GitTip").Text=ex.GetBaseException().Message;}};
   B("Folder").Click+=(s,e)=>{if(Directory.Exists(lastDir))Process.Start("explorer.exe","\""+lastDir+"\"");};
   B("Tray").Click+=(s,e)=>main.Hide(); B("Quit").Click+=(s,e)=>Quit();
   main.Closing+=(s,e)=>{if(!quitting){e.Cancel=true;main.Hide();}};
   timer.Tick+=async(s,e)=>{
    if(busy||quitting||polling!=null)return;
    polling=Poll();
    try{await polling;}finally{polling=null;}
   };
  }
  public int Run(Application app,bool check){
   StartEngine();
   using(var stream=new MemoryStream(Program.Resource("Main.xaml")))main=(Window)XamlReader.Load(stream);
   testing=check;
   if(Program.Unified){
    using(var stream=new MemoryStream(Program.Resource("Ports.xaml")))portView=(StackPanel)XamlReader.Load(stream);
    var panel=Find<StackPanel>("MapPage");
    panel.Children.Clear();panel.Children.Add(portView);
    main.Width=980;main.Height=710;main.MinWidth=866;
   }
   using(var stream=new MemoryStream(Program.Resource("brand.png"))){
    var icon=System.Windows.Media.Imaging.BitmapFrame.Create(stream,System.Windows.Media.Imaging.BitmapCreateOptions.None,System.Windows.Media.Imaging.BitmapCacheOption.OnLoad);
    main.Icon=icon;Find<Image>("AppIcon").Source=icon;
   }
   app.MainWindow=main;
   Wire();Select("Connection");Render(new Reply());
   Label("Listen").Text="127.0.0.1  ·  "+port;
   Directory.CreateDirectory(LoginHome);
   if(File.Exists(addressFile))Box("Address").Text=File.ReadAllText(addressFile).Trim();
   if(check){
    app.Startup+=async(s,e)=>{
     try{
      var st=await Api(new {action="status"});
      if(st.Online)throw new Exception("expected offline");
      if((await Api(new{action="validate",url="http://127.0.0.1:11021"+Program.BasePath+"/"})).Origin!="http://127.0.0.1:11021")throw new Exception("validate failed");
      Render(await Api(new{action="bandwidth",Rate=160}));
      if(state.Rate!=160||Box("Rate").Text!="160")throw new Exception("下载限速设置未生效");
      await EnvironmentForDevice();
      if(!Program.Unified)await ReadTasks();
      await Diagnose("");
      if(!Label("Report").Text.Contains("本机回环端口"))throw new Exception("诊断报告异常");
      if(Program.Unified&&!Label("Report").Text.StartsWith("Fn统一网关 "+Program.GatewayVersion+"  ·"))throw new Exception("诊断版本与程序版本不一致");
      foreach(var key in Program.Unified?new[]{"Connection","Map","Diagnostics","Settings"}:new[]{"Connection","Git","Tasks","Map","Diagnostics","Settings"}){
       Select(key);main.Measure(new Size(914,650));main.Arrange(new Rect(0,0,914,650));main.UpdateLayout();
       RenderPreview(key);
      }
      if(Program.Unified){
       EnableFirstLaunch();
       if(testRun!=AutoCommand(true))throw new Exception("首次连接未默认为托盘启动");
       Find<ComboBox>("StartMode").SelectedIndex=0;
      }
      Find<CheckBox>("AutoStart").IsChecked=true;StartupOptions(true);
      if(testRun!=AutoCommand(false))throw new Exception("autostart show");
      Find<ComboBox>("StartMode").SelectedIndex=1;
      if(testRun!=AutoCommand(true))throw new Exception("autostart tray");
      Find<CheckBox>("AutoStart").IsChecked=false;StartupOptions(true);
      EnableFirstLaunch();
      if(testRun!=null)throw new Exception("autostart disabled");
      await TestFixture();
      if(Program.Unified)await TestPortMenu();
      quitting=true;app.Shutdown(0);
     }catch(Exception err){Console.Error.WriteLine(err.ToString());quitting=true;app.Shutdown(2);}
    };
    return app.Run();
   }
   tray=new Forms.NotifyIcon{Icon=Drawing.Icon.ExtractAssociatedIcon(Assembly.GetExecutingAssembly().Location),Text="Fn统一网关",Visible=true};
   tray.DoubleClick+=(s,e)=>Show();tray.ContextMenu=new Forms.ContextMenu();
   tray.ContextMenu.MenuItems.Add("打开 Fn统一网关",(s,e)=>Show());
   if(!Program.Unified)tray.ContextMenu.MenuItems.Add("Git 仓库",async(s,e)=>{Show();Select("Git");if(state.Online)await Guard(Catalog);});
   if(!Program.Unified)tray.ContextMenu.MenuItems.Add("下载任务",async(s,e)=>{Show();Select("Tasks");await Guard(ReadTasks);});
   tray.ContextMenu.MenuItems.Add(Program.Unified?"端口转发":"HTTP 转发",async(s,e)=>{Show();Select("Map");if(state.Online)await Guard(RefreshLinks);});
   if(Program.Unified)WireFavoriteMenu();
   tray.ContextMenu.MenuItems.Add("退出助手",(s,e)=>Quit());
   if(LoadConnection())app.Startup+=async(s,e)=>{Render(state);await Guard(ResumeConnection);};
   if(Program.Unified){
    main.Dispatcher.BeginInvoke(System.Windows.Threading.DispatcherPriority.ApplicationIdle,new Action(async()=>await ConfirmUpdateStartup()));
    Task.Run(()=>UpdateApplier.CleanOldFiles(Path.Combine(Program.Home,"updates")));
   }
   timer.Start();if(!silent)main.Show();return app.Run();
  }
 }
}
