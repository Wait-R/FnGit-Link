using System;
using System.IO;
using System.Diagnostics;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Text.RegularExpressions;
using Microsoft.Web.WebView2.Wpf;
using Microsoft.Web.WebView2.Core;
using Forms=System.Windows.Forms;

namespace FnGit {
 internal partial class Desktop{
  CoreWebView2Environment browser;
  Window needsLogin;
  async void ShowLoginRequired(Window source){
   if(needsLogin==source||state.Online)return;
   needsLogin=source;
   Render(state);
   if(tray==null||main.IsVisible)return;
   // 飞牛首页启动时可能先返回未登录，稍后自行续期。避免在正常续期时弹出误报。
   await Task.Delay(8000);
   if(!quitting&&needsLogin==source&&!state.Online&&tray!=null&&!main.IsVisible)
    tray.ShowBalloonTip(6000,"Fn统一网关","飞牛登录已失效，请打开网关重新登录。",Forms.ToolTipIcon.Info);
  }
  void ShowLoginWindow(){
   var win=login??session;
   if(win!=null){win.Show();win.WindowState=WindowState.Normal;win.Activate();}
  }
  async Task<CoreWebView2Environment> EnvironmentForDevice(){
   if(browser==null){
    CoreWebView2Environment.SetLoaderDllFolderPath(Program.Bin);
    browser=await CoreWebView2Environment.CreateAsync(null,Path.Combine(LoginHome,"WebView"),new CoreWebView2EnvironmentOptions("--disable-background-networking --disable-sync --no-first-run"));
   }
   return browser;
  }
  void CloseSession(){
   if(session==null)return;
   var old=session;session=null;old.Close();
  }
  static bool IsEntry(string raw){
   return Regex.IsMatch(raw,@"^https://fnos\.net/[a-zA-Z0-9_-]{1,100}/?$",RegexOptions.IgnoreCase);
  }
  async Task<Window> Web(Window old,string url,string title,bool bridge,bool authorize=false){
   if(old!=null)old.Close();
   var uri=new Uri(url);var host=uri.GetLeftPart(UriPartial.Authority);
   bool shortURL=authorize&&IsEntry(url);
   var control=new WebView2();
   var w=new Window{Content=control,Title=title+"   ·   "+host,Width=bridge?915:1100,Height=720,MinHeight=440,MinWidth=660,WindowStartupLocation=WindowStartupLocation.CenterScreen};
   var probe=new System.Windows.Threading.DispatcherTimer{Interval=TimeSpan.FromSeconds(2)};
   bool accepted=false;
   var health=new LoginProbe();
   w.Closing+=(s,e)=>{if(bridge&&!quitting&&w==session){e.Cancel=true;w.Hide();}};
   w.Closed+=(s,e)=>{
    probe.Stop();control.Dispose();if(w==manager)manager=null;
    if(needsLogin==w)needsLogin=null;
    if(w==login){login=null;if(!quitting)Render(state);}
   };
   if((silent||recovering||Program.Unified&&bridge&&login!=null&&!login.IsVisible)&&(bridge||authorize)){
    w.ShowActivated=false;w.ShowInTaskbar=false;w.Opacity=0;
    w.Show();w.Hide();w.Opacity=1;w.ShowInTaskbar=true;w.ShowActivated=true;
   }else w.Show();
   try{
    await control.EnsureCoreWebView2Async(await EnvironmentForDevice());
    var core=control.CoreWebView2;
    core.Settings.AreHostObjectsAllowed=false;core.Settings.IsWebMessageEnabled=authorize||(Program.Unified&&bridge);
    core.Settings.IsPasswordAutosaveEnabled=false;core.Settings.IsGeneralAutofillEnabled=false;
    core.NewWindowRequested+=(s,e)=>{
     e.Handled=true;
     if(shortURL&&e.Uri!=null&&e.Uri.StartsWith("https://",StringComparison.OrdinalIgnoreCase)){
      string next=e.Uri;
      w.Dispatcher.BeginInvoke(new Action(()=>{if(login==w&&!quitting)core.Navigate(next);}));
     }
    };
    core.NavigationStarting+=(s,e)=>{
     Uri target;
     if(!Uri.TryCreate(e.Uri,UriKind.Absolute,out target)||target.UserInfo!=""){e.Cancel=true;return;}
     var dest=target.GetLeftPart(UriPartial.Authority);
     if(String.Equals(host,dest,StringComparison.OrdinalIgnoreCase))return;
     if(shortURL&&target.Scheme=="https"&&target.HostNameType==UriHostNameType.Dns){
      // Never silently grant a new host access to the desktop bridge.
      if(dest==device||target.Host.EndsWith(".fnos.net",StringComparison.OrdinalIgnoreCase)){
       host=dest;w.Title=title+"   ·   "+host;return;
      }
      e.Cancel=true;
      w.Dispatcher.BeginInvoke(new Action(()=>{
       if(w!=login||quitting)return;
       if(silent){Label("Message").Text="设备地址已变化，请断开并重新确认飞牛地址。";return;}
       if(MessageBox.Show(w,"FN Connect 请求打开以下设备，请核对地址后继续。\n\n"+dest,"确认飞牛设备",MessageBoxButton.YesNo,MessageBoxImage.Question,MessageBoxResult.No)==MessageBoxResult.Yes&&login==w){
        host=dest;w.Title=title+"   ·   "+host;core.Navigate(target.AbsoluteUri);
       }
      }));
      return;
     }
     e.Cancel=true;Label("Message").Text="已阻止跨设备跳转，请核对飞牛地址。";
    };
    if(authorize||Program.Unified&&bridge){
     // FN Connect 在登录失效时也可能返回 200。只传回状态，登录信息留在官方页面。
     if(Program.Unified){
      w.IsVisibleChanged+=(s,e)=>{if(w.IsVisible)health.Next=DateTime.MinValue;};
      core.NavigationStarting+=(s,e)=>{if(!e.Cancel)health.Navigating=true;};
      core.ProcessFailed+=(s,e)=>{
       if(e.ProcessFailedKind==CoreWebView2ProcessFailedKind.BrowserProcessExited){
        browser=null;health.BrowserLost=true;health.Loaded(false,DateTime.UtcNow);
       }else if(e.ProcessFailedKind==CoreWebView2ProcessFailedKind.RenderProcessExited)
        health.Loaded(false,DateTime.UtcNow);
      };
     }
     Func<Task> check=async()=>{
      if(quitting||accepted||state.IdentityChanged||(bridge?session!=w:login!=w))return;
      try{
       if(Program.Unified){
        var now=DateTime.UtcNow;
        if(!health.Due(now,state.Online,bridge))return;
        if(health.Failed){
         if(bridge){
          if(!state.Online)await Recover(w,health);
         }else if(health.BrowserLost)await ReopenLogin(w,health,url);
         else core.Navigate(url);
         return;
        }
       }
       if(host=="https://fnos.net")return;
       if(new Uri(core.Source).GetLeftPart(UriPartial.Authority)!=host)return;
       var script=@"(()=>{if(window.__fngitWaiting)return;window.__fngitWaiting=true;fetch('/app/fngitlink/v1/session',{credentials:'same-origin',mode:'same-origin',redirect:'error',cache:'no-store',signal:AbortSignal.timeout(4500)}).then(r=>r.ok?r.text():'').then(v=>{if(v==='FnGit Link ready')window.chrome.webview.postMessage('ready')}).catch(()=>{}).finally(()=>{window.__fngitWaiting=false})})()";
       if(Program.Unified)script=@"(()=>{
        if(typeof stopped==='boolean'&&stopped&&document.getElementById('end')?.hidden){
         window.chrome.webview.postMessage('stopped');return;
        }
        if(window.__fngitWaiting)return;window.__fngitWaiting=true;
        fetch('/app/fngateway/v1/session',{credentials:'same-origin',mode:'same-origin',redirect:'error',cache:'no-store',signal:AbortSignal.timeout(4500)})
        .then(r=>r.status===401?'invalid token':r.ok?r.text():'')
        .then(v=>{if(v==='FnGateway ready'){
           const idle=typeof stopped==='boolean'&&!stopped&&typeof retryTimer!=='undefined'&&retryTimer===null&&
             document.getElementById('state')?.textContent==='已断开';
           window.chrome.webview.postMessage(idle?'idle':'ready');
          }
                  else window.chrome.webview.postMessage(v.trim()==='invalid token'?'expired':'unavailable')})
        .catch(()=>window.chrome.webview.postMessage('unavailable')).finally(()=>{window.__fngitWaiting=false})})()";
       await core.ExecuteScriptAsync(script);
      }catch(Exception){/* Navigation may have disposed the previous document. */}
     };
     core.WebMessageReceived+=(s,e)=>{
      Uri src;
      if(quitting||accepted||health.Navigating||(bridge?session!=w:login!=w)||!Uri.TryCreate(e.Source,UriKind.Absolute,out src)||src.GetLeftPart(UriPartial.Authority)!=host||host=="https://fnos.net")return;
      if(Program.Unified){
       if(state.IdentityChanged||health.Stopped)return;
       if(bridge&&e.WebMessageAsJson=="\"stopped\""){
        if(busy)return;
        health.Stopped=true;
        w.Dispatcher.BeginInvoke(new Action(async()=>{
         if(!quitting&&session==w)await Guard(Disconnect);
        }));
        return;
       }
       if(health.Expired(e.WebMessageAsJson=="\"expired\"",DateTime.UtcNow)){
        ShowLoginRequired(w);
        if(!bridge&&!w.IsVisible)health.Next=DateTime.UtcNow.AddSeconds(30);
        if(bridge&&!state.Online)w.Dispatcher.BeginInvoke(new Action(async()=>await Recover(w,health)));
        return;
       }
       bool idle=bridge&&e.WebMessageAsJson=="\"idle\"";
       if(!idle&&e.WebMessageAsJson!="\"ready\"")return;
       bool renewed=needsLogin==w;
       if(renewed){needsLogin=null;Render(state);}
       if(bridge){
        if(!state.Online&&(renewed||health.Stranded(DateTime.UtcNow,idle)))
         w.Dispatcher.BeginInvoke(new Action(async()=>await Recover(w,health)));
        return;
       }
      }
      if(bridge||e.WebMessageAsJson!="\"ready\"")return;
      var final=host;
      w.Dispatcher.BeginInvoke(new Action(async()=>{
       if(accepted||quitting||busy||login!=w||host!=final)return;
       accepted=true;probe.Stop();
       if(testing&&Program.Unified&&state.Generation==0&&Environment.GetEnvironmentVariable("FNGIT_RENDER_TEST")=="1"&&new Uri(final).IsLoopback){
        using(var png=File.Create(Path.Combine(AppDomain.CurrentDomain.BaseDirectory,"FnGateway-Portal.png")))
         await core.CapturePreviewAsync(CoreWebView2CapturePreviewImageFormat.Png,png);
       }
       await Guard(async()=>await ConnectDevice(final));
       if(login==w&&!state.Online){accepted=false;probe.Start();}
      }));
     };
     probe.Tick+=async(s,e)=>await check();
     core.NavigationCompleted+=async(s,e)=>{
      if(e.WebErrorStatus==CoreWebView2WebErrorStatus.OperationCanceled)return;
      bool available=e.IsSuccess&&(!Program.Unified||e.HttpStatusCode<500);
      health.Loaded(available,DateTime.UtcNow);
      if(available)await check();
     };
     probe.Start();
    }
    core.NavigationCompleted+=(s,e)=>{if(!e.IsSuccess&&!quitting&&e.WebErrorStatus!=CoreWebView2WebErrorStatus.OperationCanceled)Label("Message").Text="飞牛页面未加载成功，请检查地址、登录和网络。";};
    core.Navigate(url);
    return w;
   }catch{w.Close();throw;}
  }
  async Task Disconnect(){
   if(File.Exists(profileFile))File.Delete(profileFile);
   pinnedUID=pinnedProfile="";nextRecovery=DateTime.MinValue;attempts=0;
   if(login!=null)login.Close();
   if(manager!=null)manager.Close();
   CloseSession();
   Render(await Api(new{action="disconnect"}));
  }
  async Task Forget(){
   if(MessageBox.Show("清除助手内的设备地址和飞牛登录状态？固定链接仍保留在本机。","忘记登录",MessageBoxButton.YesNo)!=MessageBoxResult.Yes)return;
   await Disconnect();
   var env=await EnvironmentForDevice();
   var controller=await env.CreateCoreWebView2ControllerAsync(new System.Windows.Interop.WindowInteropHelper(main).Handle);
   try{controller.IsVisible=false;await controller.CoreWebView2.Profile.ClearBrowsingDataAsync();}
   finally{controller.Close();}
   var file=addressFile;
   if(File.Exists(file))File.Delete(file);
   Box("Address").Clear();entry=device="";
   Label("Message").Text="已清除登录信息。";
  }
  async Task RetrySession(){
   if(cloning||session==null||login!=null||state.IdentityChanged)return;
   var latest=await Api(new{action="status"});
   if(latest.Online||latest.IdentityChanged||latest.Generation!=state.Generation){Render(latest);return;}
   // 只重建已断开的会话，保留原有设备配置和自动连接偏好。
   silent=false;
   if(Program.Unified){await ReplacePairing(session,latest.Generation,null);return;}
   CloseSession();
   Render(await Api(new{action="disconnect"}));
   await Connect();
  }
  async Task Connect(){
   if(cloning||login!=null||session!=null||state.Online||state.IdentityChanged)return;
   var input=Box("Address").Text.Trim();
   string first=input;
   if(!IsEntry(input)){
    var value=await Api(new{action="validate",url=input});
    first=value.Origin+"/";
    input=value.Origin;
   }
   entry=input;
   Box("Address").Text=entry;
   login=await Web(null,first,"登录飞牛 · 登录后将自动连接",false,true);
   Render(state);
  }
  async Task ConnectDevice(string host){
   if(Program.Unified&&pinnedUID!=""&&host!=device)throw new Exception("设备地址已变化，请断开并确认后再连接。");
   var response=await Api(new{action="connect",url=host,AccountID=pinnedUID,Profile=pinnedProfile});
   if(response.Origin!=host||!response.Redirect.StartsWith(host+Program.BasePath+"/#pair=",StringComparison.Ordinal))throw new Exception("连接地址异常。");
   Exception failure=null;
   try{
    session=await Web(null,response.Redirect,"设备连接",true);
    device=host;
    if(login!=null)login.Close();
    Render(response);
   }catch(Exception e){failure=e;}
   if(failure!=null){CloseSession();Render(await Api(new{action="disconnect"}));throw new Exception(failure.Message,failure);}
  }

  Repo[] catalog=new Repo[0];
  string backend="";
  void ResetCatalog(){
   catalog=new Repo[0];catalogUser="";backend="";
   Box("RepoFilter").Clear();FilterCatalog();
  }
  void FilterCatalog(){
   string choice=Projects.SelectedItem as string;
   string filter=Box("RepoFilter").Text.Trim();
   Projects.Items.Clear();
   foreach(var repo in catalog){
    if((LabelFor(repo)+" "+repo.Description).IndexOf(filter,StringComparison.OrdinalIgnoreCase)>=0)
     Projects.Items.Add(LabelFor(repo));
   }
   Label("RepoCount").Text="我的仓库   "+Projects.Items.Count+(filter!=""?" / "+catalog.Length:"");
   if(Projects.Items.Count>0)Projects.SelectedIndex=choice!=null&&Projects.Items.Contains(choice)?Projects.Items.IndexOf(choice):0;
   UpdateCommand();
  }
  async Task Catalog(){
   try{
    Label("Message").Text="正在获取仓库…";
    var info=await Api(new{action="catalog"});
    if(!Regex.IsMatch(info.uid??"","^[1-9][0-9]{0,9}$"))throw new Exception("飞牛返回的账号无效。");
    catalogUser=info.uid;backend=info.backend??"";
    catalog=Array.FindAll(info.repositories??new Repo[0],repo=>repo.State!="trash"&&(!repo.Shared||Regex.IsMatch(repo.Owner??"","^[1-9][0-9]{0,9}$"))&&Regex.IsMatch(repo.Name??"","^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$"));
    FilterCatalog();Label("Message").Text="";
   }catch(Exception e){
    ResetCatalog();
    Label("Message").Text="仓库列表获取失败，请检查连接后刷新。"+e.GetBaseException().Message;
   }
  }
  string LabelFor(Repo r){return r.Shared?r.Owner+"/"+r.Name:r.Name;}
  Repo SelectedRepo(string n){return Array.Find(catalog,r=>LabelFor(r)==n);}
  string PathFor(string name){
   var r=SelectedRepo(name);if(r==null)throw new Exception("请选择仓库。");
   return "/git/"+(r.Shared?r.Owner:catalogUser)+"/"+r.Name+".git";
  }
  string RemoteRoot(){return (IsEntry(entry)?entry.TrimEnd('/'):state.Origin)+"/app/fngitlink";}
  string CloneArgs(string name){
   string p=PathFor(name);
   string remote=RemoteRoot()+p;
   return "clone -c \"url."+origin+p+".insteadOf="+remote+"\" \""+remote+"\"";
  }
  void UpdateCommand(){
   string n=Projects.SelectedItem as string;
   bool ready=state.Online&&n!=null;
   B("Copy").IsEnabled=B("CopyRemote").IsEnabled=B("ViewRepo").IsEnabled=ready;
   B("ReleaseFiles").IsEnabled=B("Clone").IsEnabled=ready&&!cloning;
   Projects.IsEnabled=Box("RepoFilter").IsEnabled=state.Online&&!cloning&&catalog.Length>0;
   B("Refresh").IsEnabled=state.Online&&!cloning;
   B("Disconnect").IsEnabled=B("Forget").IsEnabled=!cloning;
   var repo=SelectedRepo(n);
   Label("RepoMeta").Text=repo==null?"":(repo.State=="archived"?"已归档 · 只读":repo.Busy?"正在写入":repo.Shared?(repo.Role=="write"?"协作 · 读写":repo.Role=="discuss"?"协作 · 讨论":"协作 · 只读"):"私有")+"  ·  "+repo.Default+(repo.ObjectFormat=="sha256"?"  ·  SHA-256":"  ·  SHA-1")+(backend!=""?"  ·  "+backend:"");
   Label("Repository").Text=ready?RemoteRoot()+PathFor(n):!state.Online?"请连接飞牛后选择仓库。":catalog.Length>0?"没有匹配的仓库，按 Esc 清空搜索。":"暂无可用仓库，请从仓库管理创建或刷新列表。";
   Box("Command").Text=ready?"git "+CloneArgs(n):"";
  }
  // .NET Framework rejects alternate stream paths in File.WriteAllText.
  // Use a Windows stream handle to preserve the zone before publishing.
  [System.Runtime.InteropServices.DllImport("kernel32.dll",CharSet=System.Runtime.InteropServices.CharSet.Unicode,SetLastError=true,ExactSpelling=true)]
  static extern Microsoft.Win32.SafeHandles.SafeFileHandle CreateFileW(string file,uint access,uint share,IntPtr sa,uint creation,uint flags,IntPtr template);
  static void MarkAttachment(string temp){
   using(var handle=CreateFileW(temp+":Zone.Identifier",0x40000000,0,IntPtr.Zero,2,0,IntPtr.Zero)){
    if(handle.IsInvalid)throw new IOException("无法保存 Windows 文件来源标记，请换用可写的 NTFS 文件夹。");
    var marker=System.Text.Encoding.ASCII.GetBytes("[ZoneTransfer]\r\nZoneId=3\r\n");
    using(var stream=new FileStream(handle,FileAccess.Write))stream.Write(marker,0,marker.Length);
   }
  }
  async Task SaveReleaseFile(string deviceOrigin,string owner,string project,string tag,ReleaseFile attachment,string path,System.Threading.CancellationToken ct,Action<long> progress){
   if(attachment.Size<0||attachment.Size>2147483648L||!Regex.IsMatch(attachment.SHA256??"",@"\A[0-9a-f]{64}\z"))throw new Exception("附件信息无效。");
   if(File.Exists(path)||Directory.Exists(path))throw new IOException("同名文件已存在，请选择新的文件名。");
   var temp=Path.Combine(Path.GetDirectoryName(path),"."+Guid.NewGuid().ToString("N")+".part");
   bool created=false;
   try{
    var input=new{action="release-file",Origin=deviceOrigin,Owner=owner,Name=project,Tag=tag,File=attachment.Name,Digest=attachment.SHA256};
    using(var req=new System.Net.Http.HttpRequestMessage(System.Net.Http.HttpMethod.Post,origin+"/api")){
     req.Content=new System.Net.Http.StringContent(json.Serialize(input),System.Text.Encoding.UTF8,"application/json");
     using(var res=await http.SendAsync(req,System.Net.Http.HttpCompletionOption.ResponseHeadersRead,ct)){
      if((int)res.StatusCode>=500)throw new System.Net.Http.HttpRequestException((await res.Content.ReadAsStringAsync()).Trim());
      if(!res.IsSuccessStatusCode)throw new Exception((await res.Content.ReadAsStringAsync()).Trim());
      if(res.Content.Headers.ContentLength!=attachment.Size)throw new IOException("附件长度与发布记录不一致。");
      using(var src=await res.Content.ReadAsStreamAsync())
      using(var abort=ct.Register(()=>src.Dispose()))
      using(var hash=System.Security.Cryptography.SHA256.Create()){
       long count=0;
       long reported=0;
       using(var dst=new FileStream(temp,FileMode.CreateNew,FileAccess.Write,FileShare.None,131072,true)){
        created=true;
        var buffer=new byte[131072];int n;
        while((n=await src.ReadAsync(buffer,0,buffer.Length,ct))!=0){
         count+=n;
         if(count>attachment.Size)throw new IOException("附件超过预期长度。");
         hash.TransformBlock(buffer,0,n,null,0);
         await dst.WriteAsync(buffer,0,n,ct);
         if(count-reported>=1048576||count==attachment.Size){reported=count;progress(count);}
        }
        hash.TransformFinalBlock(buffer,0,0);
       }
       if(count!=attachment.Size||!String.Equals(BitConverter.ToString(hash.Hash).Replace("-",""),attachment.SHA256,StringComparison.OrdinalIgnoreCase))
        throw new IOException("文件大小或 SHA-256 不一致，已中止保存。");
      }
     }
    }
    ct.ThrowIfCancellationRequested();
    // Keep the normal Windows zone-of-origin protection for downloaded files.
    MarkAttachment(temp);
    File.Move(temp,path);created=false;
   }finally{if(created)try{File.Delete(temp);}catch(IOException){}}
  }

  async Task PickRelease(){
   string selected=Projects.SelectedItem as string;
   var repo=SelectedRepo(selected);
   if(repo==null||!state.Online)return;
   string deviceOrigin=state.Origin,owner=repo.Shared?repo.Owner:catalogUser;
   var request=new {action="release-files",Origin=deviceOrigin,Owner=owner,Name=repo.Name};
   Label("GitTip").Text="正在读取 Release 附件…";
   var reply=await Api(request);
   if(state.Origin!=deviceOrigin||!state.Online||selected!=Projects.SelectedItem as string)throw new Exception("连接或所选仓库已经变化，请重试。");
   var versions=reply.Releases??new ReleaseGroup[0];
   if(versions.Length==0){Label("GitTip").Text="这个仓库还没有已发布的附件。";return;}
   Label("GitTip").Text="选择附件后通过当前飞牛连接下载，保存前自动校验 SHA-256。";
   var box=new StackPanel{Margin=new Thickness(24)};
   var win=new Window{Owner=main,Width=590,SizeToContent=SizeToContent.Height,ResizeMode=ResizeMode.NoResize,
    WindowStartupLocation=WindowStartupLocation.CenterOwner,Title="Release 附件 · "+selected,Content=box,Background=Color("#FFFFFF"),FontSize=14};
   var version=new ComboBox{ItemsSource=versions,DisplayMemberPath="Tag",MinHeight=32,Margin=new Thickness(0,6,0,14)};
   var files=new ListBox{SelectionMode=SelectionMode.Extended,DisplayMemberPath="Display",Height=122,Margin=new Thickness(0,6,0,12),BorderBrush=Color("#DAE3F1"),Padding=new Thickness(6)};
   var meta=new TextBlock{TextWrapping=TextWrapping.Wrap,Foreground=Color("#59636E"),MinHeight=62};
   var note=new TextBlock{TextWrapping=TextWrapping.Wrap,Margin=new Thickness(0,0,0,12),Foreground=Color("#34495E")};
   var bar=new ProgressBar{Height=6,Minimum=0,Maximum=100,Foreground=Color("#2865F6"),Margin=new Thickness(0,6,0,10)};
   var save=new Button{Content="下载并校验",MinWidth=116,Height=34,Background=Color("#2865F6"),Foreground=Color("#FFFFFF")};
   var cancel=new Button{Content="关闭",Width=84,Margin=new Thickness(10,0,0,0)};
   var buttons=new StackPanel{Orientation=Orientation.Horizontal,HorizontalAlignment=HorizontalAlignment.Right};
   var enqueue=new Button{Content="加入下载队列",MinWidth=118,Margin=new Thickness(0,0,10,0)};
   buttons.Children.Add(enqueue);
   buttons.Children.Add(save);buttons.Children.Add(cancel);
   box.Children.Add(new TextBlock{Text="发布标签",FontWeight=FontWeights.SemiBold});box.Children.Add(version);
   box.Children.Add(new TextBlock{Text="下载任务  ·  按住 Ctrl 或 Shift 多选后加入队列",FontWeight=FontWeights.SemiBold});box.Children.Add(files);
   box.Children.Add(meta);box.Children.Add(bar);box.Children.Add(note);box.Children.Add(buttons);
   System.Threading.CancellationTokenSource running=null;
   files.SelectionChanged+=(s,e)=>{
    var file=files.SelectedItem as ReleaseFile;save.IsEnabled=file!=null&&files.SelectedItems.Count==1;bar.Value=0;
    meta.Text=file==null?"":String.Format("{0:N0} 字节\nSHA-256  {1}",file.Size,file.SHA256);
    save.Content=file!=null&&file.Saved>0?"继续下载":"下载并校验";
    if(file!=null)bar.Value=file.Saved*100.0/Math.Max(1,file.Size);
    note.Text=file!=null&&file.Saved>0?"已缓存 "+(file.Saved/1048576.0).ToString("0.0")+" MiB。选择新文件名继续，完成后校验完整文件。":"请核对发布者和摘要。中断后重选同一附件可续传，不会覆盖已有文件。";
   };
   version.SelectionChanged+=(s,e)=>{var group=version.SelectedItem as ReleaseGroup;files.ItemsSource=group==null?null:group.Files;files.SelectedIndex=0;};
   version.SelectedIndex=0;
   cancel.Click+=(s,e)=>{if(running==null)win.Close();else running.Cancel();};
   win.Closing+=(s,e)=>{if(running!=null){running.Cancel();e.Cancel=true;}};
   enqueue.Click+=async(s,e)=>{
    var group=version.SelectedItem as ReleaseGroup;
    if(running!=null||files.SelectedItems.Count==0||group==null)return;
    var list=new System.Collections.Generic.List<object>();
    foreach(ReleaseFile file in files.SelectedItems)list.Add(new{File=file.Name,Digest=file.SHA256,Size=file.Size});
    string folder=TaskFolder();
    if(folder==null)return;
    enqueue.IsEnabled=save.IsEnabled=files.IsEnabled=version.IsEnabled=cancel.IsEnabled=false;
    try{
     var data=await Api(new{action="task-add",Origin=deviceOrigin,Owner=owner,Name=repo.Name,Tag=group.Tag,Session=reply.Session,Folder=folder,Items=list});
     win.Close();Select("Tasks");ShowTasks(data);
    }catch(Exception ex){
     note.Text=ex.GetBaseException().Message;
     enqueue.IsEnabled=files.IsEnabled=version.IsEnabled=cancel.IsEnabled=true;save.IsEnabled=files.SelectedItems.Count==1;
    }
   };
   save.Click+=async(s,e)=>{
    var file=files.SelectedItem as ReleaseFile;var group=version.SelectedItem as ReleaseGroup;
    if(file==null||group==null||running!=null)return;
    try{
     var suggested=file.Name??"";
     if(suggested==""||suggested.IndexOfAny(Path.GetInvalidFileNameChars())>=0||suggested=="."||suggested=="..")throw new Exception("附件文件名与 Windows 不兼容。");
     var picker=new Microsoft.Win32.SaveFileDialog{Title="将附件保存到新文件",FileName=suggested,OverwritePrompt=true,AddExtension=false};
     if(picker.ShowDialog(win)!=true)return;
     running=new System.Threading.CancellationTokenSource();
     bar.Value=0;save.IsEnabled=files.IsEnabled=version.IsEnabled=false;cancel.Content="取消下载";note.Text="准备下载…";
     for(int retry=0;;retry++){
     if(retry>0){
      note.Text="连接中断，正在重试 "+retry+" / 2";
      await Task.Delay(1000*retry,running.Token);
     }
     file.Status=retry>0?"重试中":"下载中";files.Items.Refresh();
     try{
     var speedClock=Stopwatch.StartNew();
     await SaveReleaseFile(deviceOrigin,owner,repo.Name,group.Tag,file,picker.FileName,running.Token,n=>{
      bar.Value=n*100.0/Math.Max(1,file.Size);
      double rate=n/Math.Max(0.1,speedClock.Elapsed.TotalSeconds);
      note.Text=String.Format("已处理 {0:N1} / {1:N1} MiB   ·   {2:N1} MiB/s   ·   预计剩余 {3:N0} 秒",n/1048576.0,file.Size/1048576.0,rate/1048576.0,(file.Size-n)/Math.Max(1,rate));
     });
     break;
     }catch(Exception error){
      if(running.IsCancellationRequested||retry>=2||!(error is System.Net.Http.HttpRequestException||error is IOException||error is TaskCanceledException)||File.Exists(picker.FileName))throw;
     }
     }
     file.Status="已校验";file.Saved=0;files.Items.Refresh();
     bar.Value=100;note.Text="SHA-256 校验通过，已保存到 "+picker.FileName;Label("GitTip").Text=note.Text;
    }catch(Exception err){file.Status=running!=null&&running.IsCancellationRequested?"已中断":"下载失败";files.Items.Refresh();save.Content="重新下载";note.Text=running!=null&&running.IsCancellationRequested?"下载已中断，可重新下载同一附件以继续。":err.GetBaseException().Message;bar.Value=0;}
    finally{if(running!=null)running.Dispose();running=null;save.IsEnabled=files.IsEnabled=version.IsEnabled=true;cancel.Content="关闭";}
   };
   win.ShowDialog();
  }
  async Task Clone(){
   string n=Projects.SelectedItem as string;if(cloning||!state.Online||n==null)return;
   using(var folder=new Forms.FolderBrowserDialog{Description="选择克隆到的父文件夹"}){
    if(folder.ShowDialog()!=Forms.DialogResult.OK)return;
    if(!state.Online||n!=Projects.SelectedItem as string)throw new Exception("连接或仓库选择发生变化，请重试。");
    await CloneInto(folder.SelectedPath,n);
   }
  }
  async Task CloneInto(string parent,string n){
    var selected=SelectedRepo(n);if(selected==null)throw new Exception("请选择仓库。");
    string dest=Path.Combine(parent,selected.Name);
    if(Directory.Exists(dest)||File.Exists(dest))throw new Exception("同名目录已存在，请更换位置。");
    var program=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles),"Git","cmd","git.exe");
    if(!File.Exists(program))program="git.exe";
    var lfs=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles),"Git","mingw64","bin","git-lfs.exe");
    var filters=File.Exists(lfs)?"-c \"filter.lfs.process=git-lfs filter-process\" -c filter.lfs.required=true -c \"lfs.url="+origin+PathFor(n)+"/info/lfs\" ":"";
    var start=new ProcessStartInfo(program,filters+"-c http.proxy= -c http.followRedirects=false -c credential.helper= "+CloneArgs(n).Replace("clone -c ","clone --progress -c ")+" \""+dest+"\""){
     UseShellExecute=false,CreateNoWindow=true,WorkingDirectory=parent,RedirectStandardOutput=true,RedirectStandardError=true
    };
    start.EnvironmentVariables["GIT_TERMINAL_PROMPT"]="0";start.EnvironmentVariables["GIT_ALLOW_PROTOCOL"]="http";
    start.EnvironmentVariables["GIT_CONFIG_NOSYSTEM"]="1";start.EnvironmentVariables["GIT_CONFIG_GLOBAL"]="NUL";
    start.EnvironmentVariables["GIT_CONFIG_COUNT"]="0";
    foreach(var key in new[]{"GIT_DIR","GIT_WORK_TREE","GIT_INDEX_FILE","GIT_CONFIG_PARAMETERS","GIT_TEMPLATE_DIR"})start.EnvironmentVariables.Remove(key);
    var progress=Find<ProgressBar>("GitProgress");
    progress.IsIndeterminate=true;Visible("GitProgress",true);
    start.EnvironmentVariables["LC_ALL"]="C";
    cloning=true;UpdateCommand();Label("GitTip").Text="正在克隆 "+n+"，请保持连接。";
    try{
     using(var git=Process.Start(start)){
      string error="";
      var output=git.StandardOutput.ReadToEndAsync();
      git.ErrorDataReceived+=(sender,eventArgs)=>{
       var line=eventArgs.Data;
       if(String.IsNullOrEmpty(line))return;
       var match=Regex.Match(line,@"^(Receiving objects|Resolving deltas|Updating files):\s+(\d{1,3})%");
       if(!match.Success){
        if(line.StartsWith("fatal:")||line.StartsWith("error:"))error=line.Substring(0,Math.Min(line.Length,180));
        return;
       }
       var stage=match.Groups[1].Value=="Receiving objects"?"接收对象":match.Groups[1].Value=="Resolving deltas"?"解析差异":"检出文件";
       int percent=int.Parse(match.Groups[2].Value);
       main.Dispatcher.BeginInvoke(new Action(()=>{
        if(!cloning||quitting)return;
        progress.IsIndeterminate=false;progress.Value=percent;
        Label("GitTip").Text=n+"  ·  "+stage+"  "+percent+"%";
       }));
      };
      git.BeginErrorReadLine();
      await Task.Run(()=>git.WaitForExit());await output;
      if(git.ExitCode!=0)throw new Exception("克隆失败，请检查 Git 和助手连接。"+error);
      lastDir=dest;Visible("Folder",true);Label("GitTip").Text="克隆完成  ·  "+dest+(filters==""?"  ·  若使用 LFS，请安装 Git LFS 后执行 git lfs pull":"");
     }
    }finally{cloning=false;Visible("GitProgress",false);UpdateCommand();}
  }
  // Optional desktop integration test, restricted to a disposable loopback fixture.
  // It never opens a user's stored NAS profile or accepts a remote host.
  // 仅在隔离的本机测试环境中打开模拟网页，验证真实浏览器的虚拟主机、资源和实时连接。
  async Task TestWebsite(Forward row){
   if(!testing||!Program.Unified||!ValidWebsite(row))throw new Exception("网页地址异常");
   var preview=await Web(null,row.WebURL,"网页测试",false);
   try{
    var core=((WebView2)preview.Content).CoreWebView2;
    for(int i=0;i<80;i++){
     await Task.Delay(100);
     if(core.DocumentTitle=="passed")return;
    }
    throw new Exception("网页资源或实时连接失败");
   }finally{preview.Close();}
  }
  async Task TestTCP(bool create){
   int local;
   if(!Int32.TryParse(Environment.GetEnvironmentVariable("FNGATEWAY_TEST_BIND"),out local)||local<1024||local>65535)throw new Exception("缺少 TCP 测试端口");
   var tcp=Array.Find(state.Forwards,f=>f.NAS&&f.TCP);
   if(create)Render(await Api(new{action="map-port",ID=tcp.ID,Port=local,Generation=state.Generation}));
   tcp=Array.Find(state.Forwards,f=>f.NAS&&f.TCP);
   if(!tcp.Bound||tcp.MappedPort!=local)throw new Exception("映射未恢复");
   await Task.Run(()=>{
    using(var client=new System.Net.Sockets.TcpClient("127.0.0.1",local)){
     client.ReceiveTimeout=8000;client.SendTimeout=8000;
     var sample=new byte[]{0,1,2,255,128,61,60,0};
     using(var stream=client.GetStream()){
      stream.Write(sample,0,sample.Length);
      foreach(byte item in sample)if(stream.ReadByte()!=item)throw new Exception("TCP 回显异常");
     }
    }
   });
  }
  // 在独立自检窗口实际打开 WPF 菜单，流量变化时检查按钮和弹窗的屏幕坐标。
  async Task TestPortMenu(){
   var first=new Forward{ID="menu1",Name="菜单测试",Online=true,Local=true,Enabled=true,TCP=true,
    Info=new RuleInfo{Usage=new Usage(),Reach="checking"}};
   var list=new Forward[8];list[0]=first;
   for(int i=1;i<list.Length;i++)list[i]=new Forward{ID="other"+i,Local=true,Name="测试连接 "+i};
   state=new Reply{Online=true,Ready=true,Rules=true,Forwards=list,Generation=1};
   portTab="Mine";Box("PortSearch").Clear();Select("Map");RenderPorts(state);
   main.ShowInTaskbar=false;main.ShowActivated=false;main.Opacity=0;main.Show();main.UpdateLayout();
   var rows=Find<StackPanel>("ForwardRows");
   Func<Button> button=()=>{
    var card=(DockPanel)((Border)rows.Children[0]).Child;
    var ops=(StackPanel)card.Children[0];
    return (Button)ops.Children[ops.Children.Count-1];
   };
   Action open=()=>{
    button().RaiseEvent(new RoutedEventArgs(Button.ClickEvent));
    if(portMenu==null||!portMenu.IsOpen||portMenu.PlacementTarget!=button())throw new Exception("更多操作未定位到当前按钮");
    portMenu.Opacity=0;
   };
   await Task.Delay(100);
   var target=button();
   open();await Task.Delay(200);
   var menu=portMenu;
   var position=menu.PointToScreen(new Point());
   for(int i=0;i<3;i++){
    first.Info.Usage.Sent+=4096;first.Info.Checked++;first.Requests++;
    if(i>0){first.Info.Reach="tcp";first.Active++;}
    RenderPorts(state);main.UpdateLayout();await Task.Delay(40);
    if(!menu.IsOpen||target!=button()||!target.IsVisible||menu.PointToScreen(new Point())!=position)
     throw new Exception("流量或状态刷新后更多操作偏离按钮");
   }
   menu.IsOpen=false;await Task.Delay(220);
   if(portMenu!=null||target==button())throw new Exception("菜单关闭后未补绘最新状态");
   open();
   var scroll=(DependencyObject)rows;
   while(scroll!=null&&!(scroll is ScrollViewer))scroll=System.Windows.Media.VisualTreeHelper.GetParent(scroll);
   ((ScrollViewer)scroll).ScrollToVerticalOffset(35);main.UpdateLayout();await Task.Delay(220);
   if(portMenu!=null)throw new Exception("滚动后仍显示旧菜单");
   open();state.Generation++;RenderPorts(state);
   if(portMenu!=null&&portMenu.IsOpen)throw new Exception("会话变化后旧菜单仍可操作");
   main.Hide();
  }
  // 仅本机自检：使用合成更新状态核对横幅、设置和状态文本，不访问网络。
  static void TestUpdateFiles(){
   string root=Path.Combine(Program.Home,"update-test");
   string updater=Path.Combine(root,"updater"),rollback=Path.Combine(root,"rollback"),plans=Path.Combine(root,"plans");
   Directory.CreateDirectory(updater);
   Directory.CreateDirectory(rollback);
   Directory.CreateDirectory(plans);
   string token=Guid.NewGuid().ToString("N");
   string old=Path.Combine(updater,"updater-"+token+".exe");
   string plan=Path.Combine(plans,"apply-"+token+".json");
   string keep=Path.Combine(updater,"updater-user.exe");
   string backup=Path.Combine(rollback,"FnGateway-0.3.1-"+token+".exe");
   string fresh=Path.Combine(updater,"updater-"+Guid.NewGuid().ToString("N")+".exe");
   foreach(string f in new[]{old,plan,keep,backup}){
    File.WriteAllText(f,"test");
    File.SetLastWriteTimeUtc(f,DateTime.UtcNow.AddDays(-8));
   }
   File.WriteAllText(fresh,"test");
   UpdateApplier.CleanOldFiles(root);
   if(File.Exists(old)||!File.Exists(backup)||!File.Exists(plan)||!File.Exists(fresh)||!File.Exists(keep))throw new Exception("旧更新文件清理范围错误");
   if(UpdateApplier.Preflight(fresh,rollback,32)!=UpdateApplier.HashFile(fresh))throw new Exception("更新预检摘要错误");
   File.SetAttributes(fresh,FileAttributes.ReadOnly);
   bool refused=false;
   try{UpdateApplier.Preflight(fresh,rollback,32);}catch(IOException){refused=true;}
   finally{File.SetAttributes(fresh,FileAttributes.Normal);}
   if(!refused)throw new Exception("更新预检未拒绝只读目标");
  }
  async Task TestUpdates(){
   TestUpdateFiles();
   string token=Guid.NewGuid().ToString("N"),ready=Path.Combine(Program.Home,"update-test","ready.json");
   string outcome=Path.Combine(Program.Home,"updates","result.json");
   Environment.SetEnvironmentVariable("FNGATEWAY_UPDATE_TOKEN",token);
   Environment.SetEnvironmentVariable("FNGATEWAY_UPDATE_READY",ready);
   var confirmation=ConfirmUpdateStartup();
   for(int i=0;i<40&&!File.Exists(ready);i++)await Task.Delay(50);
   if(!File.Exists(ready)||File.ReadAllText(ready)!=token)throw new Exception("引擎启动确认失败");
   File.WriteAllText(outcome,json.Serialize(new{version=Program.GatewayVersion,ok=true}));
   await confirmation;
   if(state.Update==null||state.Update.InstallResult==null||!state.Update.InstallResult.ok)throw new Exception("启动后未刷新更新结果");
   File.Delete(outcome);
   await Api(new{action="update-status"});
   foreach(string name in new[]{"UpdateBanner","UpdateText","UpdateDetail","UpdateNow","UpdateCard","UpdateStatusText","UpdateCheck","UpdAutoCheck","UpdAutoDownload","UpdAutoInstall","UpdStableOnly","UpdDelayOnActive"}){
    if(Find<FrameworkElement>(name)==null)throw new Exception("缺少更新控件 "+name);
   }
   if(Find<StackPanel>("UpdateBanner").Visibility!=Visibility.Collapsed)throw new Exception("更新横幅默认未隐藏");
   if(Find<Border>("UpdateCard").Visibility==Visibility.Collapsed)throw new Exception("更新设置卡片未显示");
   var fake=new Reply{Update=new UpdateState{Enabled=true,CurrentVersion="0.3.1",HasUpdate=true,Ready=false,Downloading=false,Phase="available",LatestVersion="0.3.2",LatestMinFnOS="0.4.4",Notes="修复若干问题\n改进下载",Size=10485760,Downloaded=0,SHA256=new string('A',64),ActiveConnections=0,Settings=new UpdateSettings{AutoCheck=true,AutoDownload=true,AutoInstall=false,StableOnly=true,DelayOnActive=true}}};
   RenderUpdate(fake);
   if(Find<StackPanel>("UpdateBanner").Visibility!=Visibility.Visible)throw new Exception("发现新版本时未显示更新横幅");
   if(!Label("UpdateText").Text.Contains("新版本"))throw new Exception("更新横幅标题异常");
   if(!Label("UpdateDetail").Text.Contains("0.3.1")||!Label("UpdateDetail").Text.Contains("0.3.2"))throw new Exception("更新横幅版本提示异常");
   if((B("UpdateNow").Content as string)!="立即更新"||!B("UpdateNow").IsEnabled)throw new Exception("立即更新按钮状态异常");
   if(Find<CheckBox>("UpdAutoCheck").IsChecked!=true||Find<CheckBox>("UpdAutoInstall").IsChecked!=false)throw new Exception("更新设置复选框未渲染");
   if(!Label("UpdateStatusText").Text.Contains("0.3.2")||!Label("UpdateStatusText").Text.Contains("修复若干问题"))throw new Exception("更新状态文本缺少版本或说明");
   fake.Update.Ready=true;fake.Update.Phase="ready";
   RenderUpdate(fake);
   if(!B("UpdateNow").IsEnabled)throw new Exception("Ready 状态下立即更新按钮不可用");
   fake.Update.Ready=false;fake.Update.Downloading=true;fake.Update.Phase="downloading";fake.Update.Downloaded=5242880;
   RenderUpdate(fake);
   if(B("UpdateNow").IsEnabled||(B("UpdateNow").Content as string)!="正在下载 50%")throw new Exception("下载进度未显示或按钮未禁用");
   fake.Update.Downloading=false;fake.Update.Ready=true;fake.Update.Phase="ready";fake.Update.Downloaded=10485760;
   fake.Update.InstallResult=new UpdateInstallResult{version="0.3.2",ok=false,rolledBack=true,message="新版本未能在限定时间内正常启动，已恢复原版本。",time=1700000000};
   RenderUpdate(fake);
   if(Find<StackPanel>("UpdateBanner").Visibility!=Visibility.Visible||!Label("UpdateText").Text.Contains("回退"))throw new Exception("回退提示未显示");
   if(!Label("UpdateStatusText").Text.Contains("已恢复原版本"))throw new Exception("更新结果未显示");
   fake.Update.HasUpdate=false;fake.Update.Ready=false;fake.Update.InstallResult=new UpdateInstallResult{version="0.3.1",ok=true,rolledBack=false,message="",time=1700000001};
   RenderUpdate(fake);
   if(Find<StackPanel>("UpdateBanner").Visibility!=Visibility.Collapsed)throw new Exception("无更新时横幅未隐藏");
   fake.Update.Phase="upToDate";fake.Update.Requirement="需要飞牛端 0.4.4";
   RenderUpdate(fake);
   if(!Label("UpdateStatusText").Text.Contains(fake.Update.Requirement)||Label("UpdateStatusText").Text.Contains("已是最新"))throw new Exception("未正确显示兼容要求");
   Render(await Api(new{action="status"}));
  }
  async Task TestFixture(){
   if(Program.Unified){TestRecovery();await TestUpdates();}
   int fixture;
   if(!int.TryParse(Environment.GetEnvironmentVariable("FNGIT_TEST_PORT"),out fixture)||fixture<1024||fixture>65535||fixture==port)return;
   string url="http://127.0.0.1:"+fixture;
   Box("Address").Text=url+Program.BasePath+"/";
   await Connect();
   try{
    for(int i=0;i<(Program.Unified?160:90);++i){
     if(Program.Unified&&needsLogin!=null)throw new Exception("短暂失效或网络错误被误判为登出");
     await Task.Delay(150);
     var s=await Api(new{action="status"});
     if(s.Online){Render(s);break;}
    }
    if(!state.Online||state.Origin!=url)throw new Exception("loopback desktop pairing failed");
    if(Program.Unified){
     var saved=File.ReadAllLines(profileFile);
     if(saved.Length!=4||saved[1]!=url||saved[2]!="1000"||saved[3]!=state.Profile||!LoadConnection())
      throw new Exception("未持久化已验证的设备与账号");
    }
    if(!Program.Unified){
     await Catalog();
     if(catalogUser!="1000"||!Projects.Items.Contains("Orchid"))throw new Exception("catalog mismatch");
     Projects.SelectedItem="Orchid";Select("Git");
     Box("RepoFilter").Text="rchI";
     if(Projects.Items.Count!=1||!B("ViewRepo").IsEnabled)throw new Exception("search failed");
     Box("RepoFilter").Text="no-repository-by-this-name";
     if(Projects.Items.Count!=0||B("Clone").IsEnabled||B("CopyRemote").IsEnabled)throw new Exception("no match failed");
     Box("RepoFilter").Clear();Projects.SelectedItem="Orchid";await Catalog();
     if((string)Projects.SelectedItem!="Orchid"||!B("CopyRemote").IsEnabled)throw new Exception("selection lost");
     if(!Box("Command").Text.Contains("/git/1000/Orchid.git"))throw new Exception("incorrect command");
     await CloneInto(Program.Home,"Orchid");
     if(!File.Exists(Path.Combine(Program.Home,"Orchid","README.md")))throw new Exception("README missing");
     Label("GitTip").Text="已完成测试克隆，README.md 校验通过。";Visible("Folder",false);
     RenderPreview("Git");
     await Diagnose(Path.Combine(Program.Home,"Orchid"));
     string report=Label("Report").Text;
     if(!report.Contains("WebSocket")||!report.Contains("已映射至当前助手")||report.Contains(url)||report.Contains("Orchid")||report.Contains(Program.Home))throw new Exception("通道或仓库诊断不符");
     Select("Diagnostics");RenderPreview("Diagnostics");
     if(Environment.GetEnvironmentVariable("FNGIT_TEST_TASKS")=="1"){
      var list=await Api(new{action="release-files",Origin=url,Owner="1000",Name="Orchid"});
      var items=new System.Collections.Generic.List<object>();
      foreach(var file in list.Releases[0].Files)items.Add(new{File=file.Name,Digest=file.SHA256,Size=file.Size});
      var dst=Directory.CreateDirectory(Path.Combine(Program.Home,"downloads"));
      var tasks=await Api(new{action="task-add",Session=list.Session,Origin=url,Owner="1000",Name="Orchid",Tag="v1",Folder=dst.FullName,Items=items});
      for(int i=0;i<80&&Array.Exists(tasks.Tasks,row=>row.State!="已完成");i++){
       await Task.Delay(100);tasks=await Api(new{action="task-list"});
      }
      ShowTasks(tasks);Select("Tasks");
      if(tasks.Tasks.Length!=2||SelectedTask==null||!B("ShowTask").IsEnabled)throw new Exception("任务列表不完整");
      foreach(var row in tasks.Tasks){
       if(row.State!="已完成"||File.ReadAllText(row.Path)!=row.File||row.Done!=row.Size)throw new Exception("下载或校验异常 "+row.Problem);
      }
     }
    }
    if(!IsEntry("https://fnos.net/test-device")||IsEntry("https://fnos.net.attacker.invalid/test-device")||IsEntry("https://fnos.net/test?x"))throw new Exception("Entry validation failed");
    if(!state.Ready)throw new Exception("forwarding unavailable");
    if(Program.Unified){
     foreach(string input in new[]{"08080 ： 80","http://localhost:8080/v1","127.0.0.1:8080","8080"}){
      Box("Target").Text=input;
      if(!B("AddForward").IsEnabled||!Label("MapHint").Text.Contains("127.0.0.1:8080"))throw new Exception("有效端口预览异常 "+input);
     }
     foreach(string input in new[]{"0:80","65536:80","8080:0","8080:65536","localhost:0",port.ToString(),""}){
      Box("Target").Text=input;
      RenderPorts(state);
      if(B("AddForward").IsEnabled||Label("MapHint").Text.Contains("将转发"))throw new Exception("错误端口未拦截 "+input);
     }
    }
    int testPort;
    bool testProbe=int.TryParse(Environment.GetEnvironmentVariable("FNGIT_TEST_MODEL"),out testPort)&&testPort>=1024&&testPort<=65535&&testPort!=port;
    Render(await Api(new{action="forward-add",target="http://127.0.0.1："+(testProbe?testPort:1234)+"/v1",name=Program.Unified?"项目看板":"LM Studio"}));
    Render(await Api(new{action="forward-add",target=Program.Unified?"8080:80":"8080",name="本地文档"}));
    int expected=Program.Unified?4:2;
    if(state.Forwards.Length!=expected||!state.Forwards[0].Online)throw new Exception("forward list failed");
    Render(await Api(new{action="forward-toggle",id=state.Forwards[1].ID,enabled=false}));
    Select("Map");
    if(Program.Unified&&testProbe){
     var website=Array.Find(state.Forwards,f=>f.NAS&&!f.TCP);
     var tcp=Array.Find(state.Forwards,f=>f.NAS&&f.TCP);
     if(website==null||tcp==null||!ValidWebsite(website)||!ValidWebsite(state.Forwards[0])||B("GitNav").Visibility!=Visibility.Collapsed||B("TasksNav").Visibility!=Visibility.Collapsed)throw new Exception("独立网关入口异常");
     if(state.Devices[0].Transport!="ws")throw new Exception("没有使用首选通道");
     string fixtureId="abcdefghijklmnopabcdefghijklmnop";
     if(ExtensionId("chrome-extension://"+fixtureId+"/")!=fixtureId)throw new Exception("扩展来源解析异常");
     Render(await Api(new{action="extension",Generation=state.Generation,ID=website.ID,Target=fixtureId}));
     if(state.ExtensionCount!=1||!Array.Exists(state.Forwards,f=>f.ID==website.ID&&f.ExtensionID==fixtureId))throw new Exception("未保存单条扩展授权");
     await TestWebsite(state.Forwards[0]);
     await TestWebsite(website);
     var hint=await Api(new{action="suggest-port",ID=tcp.ID,Generation=state.Generation});
     if(hint.Suggested<1||hint.Suggested==port)throw new Exception("无效推荐端口");
     await TestTCP(true);
    }
    if(testProbe){
     Render(await Api(new{action="device-name",Name="工作站",Generation=state.Generation}));
     if(state.Devices.Length!=1||state.Devices[0].Name!="工作站"||state.Devices[0].Services!=1)throw new Exception("设备列表异常");
     if(Program.Unified){
      var original=state.Forwards[0];
      Render(await Api(new{action="settings",ID=original.ID,Rate=96,Name="团队看板",Pin=true,Generation=state.Generation}));
      for(int i=0;i<12;i++){
       await RefreshLinks();
       if(Reach(state.Forwards[0])=="HTTP 204")break;
       await Task.Delay(180);
      }
      var saved=state.Forwards[0];
      if(!Pinned(saved)||saved.Info.Limit!=96||saved.ID!=original.ID||saved.Name!="团队看板"||saved.WebURL!=original.WebURL||Reach(saved)!="HTTP 204"||saved.Info.Usage.Sent<1||saved.Info.Usage.Received<1)
       throw new Exception("置顶、改名、网页计量或服务状态异常");
      if(!B("CopyAccount").IsEnabled)throw new Exception("缺少复制入口");
      Box("PortSearch").Text="团队";
      if(Find<StackPanel>("ForwardRows").Children.Count!=1)throw new Exception("搜索未筛选");
      Box("PortSearch").Clear();
      using(var menu=new Forms.MenuItem("常用连接")){
       FillFavorites(menu);
       if(menu.MenuItems.Count!=1||!menu.MenuItems[0].Text.Contains("团队看板"))throw new Exception("托盘快捷菜单异常");
      }
      Render(await Api(new{action="share",ID=state.Forwards[0].ID,Target="#1002",Generation=state.Generation,TTL=3600}));
      if(state.Outgoing.Length!=1||state.Outgoing[0].Expires==0)throw new Exception("桌面限时分享失败");
      Render(await Api(new{action="revoke",ID=state.Outgoing[0].ID,Generation=state.Generation}));
      if(state.Outgoing.Length!=0)throw new Exception("桌面撤销失败");
     }else{
      Render(await Api(new{action="forward-watch",Generation=state.Generation,ID=state.Forwards[0].ID,Enabled=true}));
      for(int i=0;i<40&&!(state.Forwards[0].Health??"").Contains("HTTP 204");i++){
       await Task.Delay(100);Render(await Api(new{action="status"}));
      }
      if(!(state.Forwards[0].Health??"").Contains("HTTP 204"))throw new Exception("自动检测异常");
      await CheckService(state.Forwards[0],false);
      if(!probeReport.Contains("HTTP 204"))throw new Exception("HTTP 检测异常");
      await CheckService(state.Forwards[0],true);
      if(!probeReport.Contains("共 1 项")||probeReport.Contains("fixture"))throw new Exception("模型检测异常");
     }
    }
    RenderPreview("Map");
    long old=state.Generation;
    string savedID=state.Forwards[0].ID;
    await RetrySession();
    if(!state.Online||state.Generation!=old)throw new Exception("误重置了活跃连接");
    if(Program.Unified){
     using(var mock=new System.Net.Http.HttpClient(new System.Net.Http.HttpClientHandler{UseProxy=false,AllowAutoRedirect=false})){
      using(var r=await mock.GetAsync(url+"/test-expire"))r.EnsureSuccessStatusCode();
      await ((WebView2)session.Content).CoreWebView2.ExecuteScriptAsync("stopNow()");
      for(int i=0;i<120&&(login==null||needsLogin!=login);i++){
       await Task.Delay(150);Render(await Api(new{action="status"}));
      }
      if(login==null||login.IsVisible||needsLogin!=login||!Label("SessionTip").Text.Contains("登录已失效")||
         B("CompleteLogin").Visibility==Visibility.Visible||B("OpenSession").Visibility!=Visibility.Visible)
       throw new Exception("持续失效未进入后台登录等待");
      // 只改变模拟站点的登录状态，不点击重连或启动新实例。
      using(var r=await mock.GetAsync(url+"/test-renew"))r.EnsureSuccessStatusCode();
     }
    }else{
     Render(await Api(new{action="disconnect"}));
     if(B("RetrySession").Visibility!=Visibility.Visible)throw new Exception("等待时缺少重连入口");
     await RetrySession();
    }
    for(int i=0;i<(Program.Unified?270:90);++i){
     await Task.Delay(150);
     var s=await Api(new{action="status"});
     if(s.Online){Render(s);break;}
    }
    if(!state.Online||state.Generation==old||state.Forwards.Length!=expected||state.Forwards[0].ID!=savedID||!state.Forwards[0].Online||state.Forwards[1].Online||state.Devices[0].Services!=1)
     throw new Exception("重新连接后链接、计数或暂停状态异常");
    if(Program.Unified&&testProbe){
     if(state.ExtensionCount!=1||!Array.Exists(state.Forwards,f=>f.NAS&&!f.TCP&&!String.IsNullOrEmpty(f.ExtensionID)))throw new Exception("重连后本机扩展授权丢失");
     Render(await Api(new{action="extensions-clear",Generation=state.Generation}));
     if(state.ExtensionCount!=0||state.ExtensionError)throw new Exception("清除扩展授权失败");
     if(needsLogin!=null)throw new Exception("连接恢复后仍提示登录失效");
     if(state.Devices[0].Transport!="http")throw new Exception("未切换到 HTTP 备用通道");
     await TestWebsite(Array.Find(state.Forwards,f=>f.NAS&&!f.TCP));
     await TestTCP(false);
     await RefreshLinks();
     if(!Pinned(state.Forwards[0])||state.Forwards[0].Name!="团队看板"||state.Forwards[0].Info.Limit!=96)throw new Exception("未恢复规则设置");
    }
    if(Program.Unified){
     await ((WebView2)session.Content).CoreWebView2.ExecuteScriptAsync("document.getElementById('end').click()");
     for(int i=0;i<60&&(session!=null||busy);i++){
      await Task.Delay(150);Render(await Api(new{action="status"}));
     }
     if(session!=null||login!=null||state.Online||LoadConnection()||pinnedUID!="")throw new Exception("主动断开后仍保留自动配对");
    }
    Console.WriteLine("Forward list and pause verified.");
    Console.WriteLine(Program.Unified?"独立版 WebView2 配对和网页访问通过。":"Embedded WebView2 paired, catalog and real Git clone verified.");
   }finally{
    CloseSession();
   }
  }
 }
}
