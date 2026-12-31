using System;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows;
using System.Windows.Controls;

namespace FnGit {
 // 引擎 Status.Update 的 JSON 结构（字段名与 Go 导出一致）。
 public class UpdateSettings {
  public bool AutoCheck, AutoDownload, AutoInstall, StableOnly, DelayOnActive;
 }
 public class UpdateInstallResult {
  public string version;
  public bool ok, rolledBack;
  public string message;
  public long time;
 }
 public class UpdateState {
  public bool Enabled, HasUpdate, Ready, Checking, Downloading, Handoff;
  public string CurrentVersion, Phase, LatestVersion, LatestMinFnOS, Notes, SHA256, GitHubURL, StagedPath, LastError, Requirement;
  public long Size, Downloaded;
  public long ActiveConnections;
  // 引擎可能用 Unix 秒或 RFC3339 字符串表示时间，兼容两种形式。
  public object LastCheck, LastAttempt;
  public UpdateSettings Settings;
  public UpdateInstallResult InstallResult;
 }
 // 桌面端写给替换进程的更新计划。
 public class UpdateApplyPlan {
  public string Token;
  public int OldPID;
  public string OldVersion, NewVersion, TargetPath, StagedPath, ExpectedSHA256, OldSHA256;
  public long ExpectedSize;
  public string[] Args;
  public string BackupPath, ReadyFile, ResultFile;
  public int WaitMS;
  // 缺省为 true；为空表示旧版允许自动重启。
  public bool? RestartOnRollback;
 }
 // 替换进程写给桌面引擎的结果，JSON 键必须保持小写。
 public class UpdateApplyResult {
  public string version;
  public bool ok;
  public bool rolledBack;
  public string message;
  public long time;
 }
 internal partial class Desktop {
  bool updatingUpdate, updateSaving, updateCheckInFlight, updateFlowActive, applying, waitingIdle, autoInstallBlocked;
  long requestedGeneration;
  string requestedHash, pendingUserVersion, updateError, autoInstallBlockedVersion;
  DateTime updateWiredAt = DateTime.MinValue, lastAutoCheckRequest = DateTime.MinValue;

  static UpdateSettings UpdateDefaults(){
   return new UpdateSettings{AutoCheck=true,AutoDownload=true,AutoInstall=false,StableOnly=true,DelayOnActive=true};
  }
  static UpdateSettings SettingsOf(UpdateState u){
   return u!=null&&u.Settings!=null?u.Settings:UpdateDefaults();
  }
  static string UpdateVersionText(UpdateState u){
   return u!=null&&!String.IsNullOrEmpty(u.CurrentVersion)?u.CurrentVersion:Program.GatewayVersion;
  }
  static DateTime FromUnixSeconds(double seconds){
   if(seconds<=0)return DateTime.MinValue;
   if(seconds>1e11)seconds=seconds/1000.0;
   try{return new DateTime(1970,1,1,0,0,0,DateTimeKind.Utc).AddSeconds(seconds);}catch{return DateTime.MinValue;}
  }
  static DateTime ParseUpdateTime(object value){
   if(value==null)return DateTime.MinValue;
   try{
    if(value is string){
     string s=((string)value).Trim();
     if(s.Length==0)return DateTime.MinValue;
     DateTime parsed;
     if(DateTime.TryParse(s,CultureInfo.InvariantCulture,DateTimeStyles.RoundtripKind,out parsed))return parsed.ToUniversalTime();
     double number;
     if(Double.TryParse(s,NumberStyles.Float,CultureInfo.InvariantCulture,out number))return FromUnixSeconds(number);
     return DateTime.MinValue;
    }
    if(value is DateTime)return ((DateTime)value).ToUniversalTime();
    if(value is IConvertible)return FromUnixSeconds(Convert.ToDouble(value,CultureInfo.InvariantCulture));
   }catch{}
   return DateTime.MinValue;
  }
  static string FormatUpdateTime(object value){
   DateTime time=ParseUpdateTime(value);
   return time==DateTime.MinValue?"":time.ToLocalTime().ToString("yyyy-MM-dd HH:mm",CultureInfo.InvariantCulture);
  }
  static int UpdateDownloadPercent(UpdateState u){
   if(u==null||u.Size<=0||u.Downloaded<=0)return 0;
   long percent=u.Downloaded*100/u.Size;
   if(percent<0)return 0;
   if(percent>100)return 100;
   return (int)percent;
  }
  static string FormatUpdateSize(long bytes){
   if(bytes<0)bytes=0;
   if(bytes>=1073741824L)return (bytes/1073741824.0).ToString("0.##",CultureInfo.InvariantCulture)+" GiB";
   return (bytes/1048576.0).ToString("0.#",CultureInfo.InvariantCulture)+" MiB";
  }
  static string LimitUpdateNotes(string text){
   if(String.IsNullOrEmpty(text))return "";
   text=text.Replace("\r\n","\n").Replace('\r','\n').Trim();
   if(text.Length>800)text=text.Substring(0,800)+"…";
   string[] lines=text.Split('\n');
   if(lines.Length>24){
    var builder=new StringBuilder();
    for(int i=0;i<24;i++){if(i>0)builder.Append('\n');builder.Append(lines[i].TrimEnd());}
    return builder.ToString()+"\n…";
   }
   return text;
  }
  static bool AutoInstallBlockedByResult(UpdateState u){
   var result=u==null?null:u.InstallResult;
   return result!=null&&!result.ok&&!String.IsNullOrEmpty(u.LatestVersion)&&result.version==u.LatestVersion;
  }
  bool AutoInstallWaiting(UpdateState u){
   if(u==null||!u.Enabled||!u.HasUpdate||!u.Ready)return false;
   if(applying||waitingIdle||autoInstallBlocked||AutoInstallBlockedByResult(u))return false;
   if(pendingUserVersion!=null&&pendingUserVersion==u.LatestVersion)return false;
   var settings=SettingsOf(u);
   return settings.AutoInstall&&settings.DelayOnActive&&u.ActiveConnections>0;
  }
  static void SetUpdateText(TextBlock block,string text){
   if(block==null)return;
   if(!String.Equals(block.Text??"",text??"",StringComparison.Ordinal))block.Text=text??"";
  }
  static void SetUpdateButtonText(Button button,string text){
   if(button==null)return;
   if(!String.Equals(button.Content as string,text,StringComparison.Ordinal))button.Content=text;
  }
  void SetUpdateCheck(string name,bool value,bool available){
   var box=Find<CheckBox>(name);
   if(box.IsChecked!=value)box.IsChecked=value;
   if(box.IsEnabled!=available)box.IsEnabled=available;
  }
  UpdateSettings ReadUpdateSettings(){
   return new UpdateSettings{
    AutoCheck=Find<CheckBox>("UpdAutoCheck").IsChecked==true,
    AutoDownload=Find<CheckBox>("UpdAutoDownload").IsChecked==true,
    AutoInstall=Find<CheckBox>("UpdAutoInstall").IsChecked==true,
    StableOnly=Find<CheckBox>("UpdStableOnly").IsChecked==true,
    DelayOnActive=Find<CheckBox>("UpdDelayOnActive").IsChecked==true
   };
  }

  // 仅 Unified 构建调用：绑定更新控件、启动定时检查。
  void WireUpdates(){
   updateWiredAt=DateTime.UtcNow;
   B("UpdateNow").Click+=(s,e)=>StartUpdateFlow();
   B("UpdateCheck").Click+=(s,e)=>CheckUpdatesNow();
   foreach(string name in new[]{"UpdAutoCheck","UpdAutoDownload","UpdAutoInstall","UpdStableOnly","UpdDelayOnActive"}){
    Find<CheckBox>(name).Click+=(s,e)=>{
     if(updatingUpdate)return;
     if(updateSaving){RenderUpdateView(state.Update);return;}
     SaveUpdateSettings();
    };
   }
   timer.Tick+=(s,e)=>UpdateTick();
   RenderUpdateView(state.Update);
  }
  // 旧版（非 Unified）隐藏更新入口。
  void HideUpdates(){
   Visible("UpdateCard",false);
   Visible("UpdateBanner",false);
  }
  // 在 Render(Reply) 末尾调用；渲染状态并推进安装流程。
  void RenderUpdate(Reply s){
   if(!Program.Unified)return;
   var u=s==null?null:s.Update;
   RenderUpdateView(u);
   if(testing||quitting)return;
   ContinueUpdateFlow(s);
  }
  void RenderUpdateView(UpdateState u){
   bool wasUpdating=updatingUpdate;
   updatingUpdate=true;
   try{
    bool enabled=u!=null&&u.Enabled;
    var settings=SettingsOf(u);
    SetUpdateCheck("UpdAutoCheck",settings.AutoCheck,enabled&&!updateSaving);
    SetUpdateCheck("UpdAutoDownload",settings.AutoDownload,enabled&&!updateSaving);
    SetUpdateCheck("UpdAutoInstall",settings.AutoInstall,enabled&&!updateSaving);
    SetUpdateCheck("UpdStableOnly",settings.StableOnly,enabled&&!updateSaving);
    SetUpdateCheck("UpdDelayOnActive",settings.DelayOnActive,enabled&&!updateSaving);
    bool checking=u!=null&&(u.Checking||u.Phase=="checking"||updateCheckInFlight);
    var checkButton=B("UpdateCheck");
    bool checkEnabled=enabled&&!checking&&!updateSaving;
    if(checkButton.IsEnabled!=checkEnabled)checkButton.IsEnabled=checkEnabled;
    SetUpdateButtonText(checkButton,checking?"正在检查…":"检查更新");
    var banner=Find<StackPanel>("UpdateBanner");
    var nowButton=B("UpdateNow");
    var installResult=u==null?null:u.InstallResult;
    bool rolledBack=installResult!=null&&installResult.rolledBack&&!installResult.ok;
    bool rolledBackCurrent=rolledBack&&(String.IsNullOrEmpty(u.LatestVersion)||installResult.version==u.LatestVersion);
    bool showBanner=enabled&&(u.HasUpdate||rolledBack);
    var wantedBanner=showBanner?Visibility.Visible:Visibility.Collapsed;
    if(banner.Visibility!=wantedBanner)banner.Visibility=wantedBanner;
    if(showBanner){
     bool downloading=u.HasUpdate&&!u.Ready&&u.Downloading;
     string title=rolledBackCurrent?"更新失败已回退":"发现新版本";
     if(applying)title="正在更新客户端";
     SetUpdateText(Label("UpdateText"),title);
     string current=UpdateVersionText(u);
     string detail;
     if(u.HasUpdate&&!String.IsNullOrEmpty(u.LatestVersion))detail="当前 "+current+" → "+u.LatestVersion;
     else detail="当前 "+current+"，可稍后重试";
     if(u.HasUpdate){
      if(waitingIdle)detail+="\n当前有 "+u.ActiveConnections+" 个活动连接，空闲后自动更新";
      else if(AutoInstallWaiting(u))detail+="\n将在连接空闲后自动更新";
      else if(applying)detail+="\n正在准备更新，请稍候…";
      else if(downloading)detail+="\n正在下载安装包…";
      else if(rolledBackCurrent)detail+="\n自动更新已暂停，可手动重试";
      else if(u.Ready)detail+="\n安装包已就绪";
     }
     SetUpdateText(Label("UpdateDetail"),detail);
     var buttonVisibility=u.HasUpdate?Visibility.Visible:Visibility.Collapsed;
     if(nowButton.Visibility!=buttonVisibility)nowButton.Visibility=buttonVisibility;
     string buttonText;
     bool buttonEnabled;
     if(applying){buttonText="正在更新…";buttonEnabled=false;}
     else if(downloading){buttonText="正在下载 "+UpdateDownloadPercent(u)+"%";buttonEnabled=false;}
     else{buttonText="立即更新";buttonEnabled=u.HasUpdate&&!String.IsNullOrEmpty(u.LatestVersion)&&!quitting;}
     SetUpdateButtonText(nowButton,buttonText);
     if(nowButton.IsEnabled!=buttonEnabled)nowButton.IsEnabled=buttonEnabled;
    }
    SetUpdateText(Label("UpdateStatusText"),BuildUpdateStatus(u));
   }finally{updatingUpdate=wasUpdating;}
  }
  string BuildUpdateStatus(UpdateState u){
   var builder=new StringBuilder();
   string current=UpdateVersionText(u);
   builder.Append("当前版本：").Append(current);
   if(u==null||!u.Enabled){
    bool reading=u==null&&updateWiredAt!=DateTime.MinValue&&(DateTime.UtcNow-updateWiredAt).TotalSeconds<4;
    builder.Append("\n").Append(reading?"正在读取更新状态…":"当前构建未启用客户端更新。");
    if(!String.IsNullOrEmpty(updateError))builder.Append("\n错误：").Append(updateError);
    return builder.ToString();
   }
   var settings=SettingsOf(u);
   bool checking=u.Checking||u.Phase=="checking"||updateCheckInFlight;
   if(checking)builder.Append("\n最近检查：正在检查更新…");
   else{
    string last=FormatUpdateTime(u.LastCheck);
    builder.Append("\n最近检查：").Append(last.Length==0?"尚未检查":last);
    if(!settings.AutoCheck)builder.Append("（自动检查已关闭）");
   }
   if(u.Downloading&&!u.Ready){
    builder.Append("\n正在下载：").Append(UpdateDownloadPercent(u)).Append("%");
    if(u.Size>0)builder.Append("（").Append(FormatUpdateSize(u.Downloaded)).Append(" / ").Append(FormatUpdateSize(u.Size)).Append("）");
   }
   if(u.HasUpdate&&!String.IsNullOrEmpty(u.LatestVersion)){
    builder.Append("\n可用新版本：").Append(u.LatestVersion);
    if(!String.IsNullOrEmpty(u.LatestMinFnOS))builder.Append("（需要飞牛 ").Append(u.LatestMinFnOS).Append(" 或更高）");
    if(u.Ready)builder.Append("  ·  安装包已就绪");
    else if(u.Downloading)builder.Append("  ·  下载中");
    else if(u.Phase=="failed")builder.Append("  ·  更新准备失败");
    string notes=LimitUpdateNotes(u.Notes);
    if(notes.Length>0)builder.Append("\n更新说明：\n").Append(notes);
   }else if(u.Phase=="upToDate"&&String.IsNullOrEmpty(u.Requirement)){
    builder.Append("\n当前已是最新版本。");
   }
   if(!String.IsNullOrEmpty(u.Requirement))builder.Append("\n").Append(u.Requirement);
   if(waitingIdle&&u.HasUpdate)builder.Append("\n等待活动连接结束：当前有 ").Append(u.ActiveConnections).Append(" 个活动连接，空闲后将立即更新。");
   else if(AutoInstallWaiting(u))builder.Append("\n将在连接空闲后自动更新（当前有 ").Append(u.ActiveConnections).Append(" 个活动连接）。");
   else if(applying)builder.Append("\n正在准备更新，程序即将重启…");
   builder.Append("\n活动连接：").Append(u.ActiveConnections).Append(" 个");
   var result=u.InstallResult;
   if(result!=null){
    if(result.ok)builder.Append("\n上次更新：已成功更新到 ").Append(String.IsNullOrEmpty(result.version)?u.LatestVersion:result.version).Append("。");
    else if(result.rolledBack)builder.Append("\n上次更新未成功，已恢复原版本。").Append(String.IsNullOrEmpty(result.message)?"":" "+result.message);
    else builder.Append("\n上次更新未成功。").Append(String.IsNullOrEmpty(result.message)?"":" "+result.message);
   }
   if(!String.IsNullOrEmpty(u.LastError))builder.Append("\n错误：").Append(u.LastError);
   if(!String.IsNullOrEmpty(updateError)&&updateError!=u.LastError)builder.Append("\n错误：").Append(updateError);
   return builder.ToString();
  }

  // 设置变更立即保存；失败时回滚 UI 到状态值。
  async void SaveUpdateSettings(){
   if(!Program.Unified||testing||quitting||updatingUpdate||updateSaving)return;
   var u=state.Update;
   if(u==null||!u.Enabled)return;
   updateSaving=true;
   var pending=ReadUpdateSettings();
   try{
    var reply=await Api(new{action="update-settings",Settings=pending});
    updateError=null;
    updateSaving=false;
    Render(reply);
   }catch(Exception ex){
    updateError="保存更新设置失败："+ex.GetBaseException().Message;
    Label("Message").Text=updateError;
    updateSaving=false;
    RenderUpdateView(state.Update);
   }finally{updateSaving=false;}
  }
  // 手动点击“检查更新”。
  async void CheckUpdatesNow(){
   if(!Program.Unified||testing||quitting||updateCheckInFlight)return;
   var u=state.Update;
   if(u==null||!u.Enabled)return;
   updateError=null;
   updateCheckInFlight=true;
   RenderUpdateView(state.Update);
   try{
    var reply=await Api(new{action="update-check"});
    updateError=null;
    Render(reply);
   }catch(Exception ex){
    updateError="检查更新失败："+ex.GetBaseException().Message;
    Label("Message").Text=updateError;
   }finally{
    updateCheckInFlight=false;
    RenderUpdateView(state.Update);
   }
  }
  // 2 秒定时器：启动约 3 秒后首次自动检查，之后每 6 小时最多一次。
  async void UpdateTick(){
   if(!Program.Unified||testing||quitting||updateCheckInFlight||updateFlowActive||applying)return;
   try{
    var u=state.Update;
    if(u==null||!u.Enabled)return;
    if(u.Checking||u.Phase=="checking")return;
    var settings=SettingsOf(u);
    if(!settings.AutoCheck)return;
    DateTime now=DateTime.UtcNow;
    if(updateWiredAt==DateTime.MinValue||(now-updateWiredAt).TotalSeconds<3)return;
    if(lastAutoCheckRequest!=DateTime.MinValue&&(now-lastAutoCheckRequest).TotalHours<6)return;
    DateTime lastAttempt=ParseUpdateTime(u.LastAttempt);
    if(lastAttempt!=DateTime.MinValue&&(now-lastAttempt).TotalHours<6)return;
    updateCheckInFlight=true;
    try{
     var reply=await Api(new{action="update-check"});
     lastAutoCheckRequest=DateTime.UtcNow;
     updateError=null;
     Render(reply);
    }catch(Exception ex){
     lastAutoCheckRequest=DateTime.UtcNow;
     updateError="自动检查更新失败："+ex.GetBaseException().Message;
     RenderUpdateView(state.Update);
    }finally{
     updateCheckInFlight=false;
     RenderUpdateView(state.Update);
    }
   }catch(Exception){}
  }
  // 用户点击“立即更新”：未就绪则先下载，已就绪则直接进入安装流程。
  async void StartUpdateFlow(){
   if(!Program.Unified||testing||quitting||applying)return;
   try{
    var u=state.Update;
    if(u==null||!u.Enabled||!u.HasUpdate||String.IsNullOrEmpty(u.LatestVersion))return;
    pendingUserVersion=u.LatestVersion;
    requestedGeneration=state.Generation;
    requestedHash=u.SHA256;
    waitingIdle=false;
    autoInstallBlocked=false;
    autoInstallBlockedVersion=null;
    updateError=null;
    if(!u.Ready){
     var reply=await Api(new{action="update-download"});
     updateError=null;
     Render(reply);
    }else{
     RenderUpdateView(state.Update);
     ContinueUpdateFlow(state);
    }
   }catch(Exception ex){
    updateError="开始更新失败："+ex.GetBaseException().Message;
    Label("Message").Text=updateError;
    RenderUpdateView(state.Update);
   }
  }
  // 每轮 Render/轮询后推进：用户请求确认、等待空闲、自动安装。
  async void ContinueUpdateFlow(Reply s){
   if(!Program.Unified||testing||quitting||applying||updateFlowActive)return;
   var u=s==null?null:s.Update;
   if(u==null||!u.Enabled)return;
   string latest=u.LatestVersion??"";
   if(!u.HasUpdate){
    waitingIdle=false;
    pendingUserVersion=null;
    return;
   }
   if((pendingUserVersion!=null||waitingIdle)&&(requestedGeneration!=s.Generation||requestedHash!=u.SHA256||pendingUserVersion!=latest)){
    waitingIdle=false;
    pendingUserVersion=null;
   }
   if(autoInstallBlocked&&autoInstallBlockedVersion!=null&&autoInstallBlockedVersion!=latest){
    autoInstallBlocked=false;
    autoInstallBlockedVersion=null;
   }
   bool userRequested=!waitingIdle&&pendingUserVersion!=null&&pendingUserVersion==latest&&latest.Length>0;
   if(!u.Ready||u.Checking||u.Downloading)return;
   long active=u.ActiveConnections;
   var settings=SettingsOf(u);
   updateFlowActive=true;
   try{
    if(userRequested){
     if(settings.DelayOnActive&&active>0){
      var choice=MessageBox.Show("当前有 "+active+" 个活动连接，立即更新会中断正在使用的连接。\n\n是：立即更新\n否：等待连接空闲后更新","安装客户端更新",MessageBoxButton.YesNo,MessageBoxImage.Warning,MessageBoxResult.No);
      if(choice!=MessageBoxResult.Yes){
       waitingIdle=true;
       RenderUpdateView(state.Update);
       return;
      }
     }
     pendingUserVersion=null;
     waitingIdle=false;
     await BeginInstall(s,settings.DelayOnActive&&active>0,false);
     return;
    }
    if(waitingIdle){
     if(active==0){
      waitingIdle=false;
      pendingUserVersion=null;
      await BeginInstall(s,false,false);
     }
     return;
    }
    if(settings.AutoInstall&&!autoInstallBlocked&&!AutoInstallBlockedByResult(u)&&(!settings.DelayOnActive||active==0)){
     await BeginInstall(s,false,true);
    }
   }catch(Exception ex){
    applying=false;
    updateError="更新流程失败："+ex.GetBaseException().Message;
    Label("Message").Text=updateError;
    RenderUpdateView(state.Update);
   }finally{updateFlowActive=false;}
  }
  async void ResumeConnections(){
   try{await Api(new{action="update-resume"});}catch{}
  }
  async Task BeginInstall(Reply expected,bool force,bool automatic){
   if(applying||testing||quitting)return;
   applying=true;
   bool handedOff=false,handoffRequested=false;
   string planPath=null,updaterExe=null;
   try{
    var prepared=await Api(new{action="update-prepare"});
    Render(prepared);
    var u=prepared.Update;
    if(u==null||!u.HasUpdate||!u.Ready||String.IsNullOrEmpty(u.StagedPath)||!File.Exists(u.StagedPath)){
     FailInstall("安装包尚未准备就绪，请稍后重试。");
     return;
    }
    if(prepared.Generation!=expected.Generation||u.LatestVersion!=expected.Update.LatestVersion||u.SHA256!=expected.Update.SHA256){
     FailInstall("当前连接或更新版本已变化，请重新确认。");
     return;
    }
    if(String.IsNullOrEmpty(u.SHA256)){FailInstall("更新信息缺少安装包摘要，已取消更新。");return;}
    if(String.IsNullOrEmpty(u.LatestVersion)){FailInstall("更新信息缺少新版本号，已取消更新。");return;}
    string stagedPath=Path.GetFullPath(u.StagedPath);
    string currentExe=Assembly.GetExecutingAssembly().Location;
    if(String.IsNullOrEmpty(currentExe)||!File.Exists(currentExe)){FailInstall("找不到当前程序文件，无法准备更新。");return;}
    if(AnotherUpdateInstanceRunning(currentExe)){
     FailInstall("检测到另一个 FnGateway 实例正在使用同一程序文件，请先退出它再更新。");
     return;
    }
    string actual=await Task.Run(()=>HashUpdateFile(stagedPath));
    if(!String.Equals(actual,u.SHA256,StringComparison.OrdinalIgnoreCase)){
     FailInstall("安装包校验失败（SHA-256 不一致），已取消更新。");
     return;
    }
    long stagedSize=new FileInfo(stagedPath).Length;
    string updatesDir=Path.Combine(Program.Home,"updates");
    string plansDir=Path.Combine(updatesDir,"plans");
    string rollbackDir=Path.Combine(updatesDir,"rollback");
    string readyDir=Path.Combine(updatesDir,"ready");
    string updaterDir=Path.Combine(updatesDir,"updater");
    Directory.CreateDirectory(plansDir);
    Directory.CreateDirectory(rollbackDir);
    Directory.CreateDirectory(readyDir);
    Directory.CreateDirectory(updaterDir);
    string token=Guid.NewGuid().ToString("N");
    planPath=Path.Combine(plansDir,"apply-"+token+".json");
    string backupPath=Path.Combine(rollbackDir,"FnGateway-"+SafeUpdateName(Program.GatewayVersion)+"-"+token+".exe");
    string readyFile=Path.Combine(readyDir,token+".json");
    string resultFile=Path.Combine(updatesDir,"result.json");
    string oldHash=await Task.Run(()=>UpdateApplier.Preflight(currentExe,rollbackDir,stagedSize));
    var plan=new UpdateApplyPlan{
     OldSHA256=oldHash,
     Token=token,
     OldPID=Process.GetCurrentProcess().Id,
     OldVersion=Program.GatewayVersion,
     NewVersion=u.LatestVersion,
     TargetPath=currentExe,
     StagedPath=stagedPath,
     ExpectedSHA256=u.SHA256.ToLowerInvariant(),
     ExpectedSize=stagedSize,
     Args=RestartUpdateArguments(),
     BackupPath=backupPath,
     ReadyFile=readyFile,
     ResultFile=resultFile,
     WaitMS=30000,
     RestartOnRollback=true
    };
    File.WriteAllText(planPath,json.Serialize(plan),new UTF8Encoding(false));
    updaterExe=Path.Combine(updaterDir,"updater-"+token+".exe");
    string currentCopy=currentExe;
    string updaterCopy=updaterExe;
    await Task.Run(()=>{
     File.Copy(currentCopy,updaterCopy,false);
     if(HashUpdateFile(updaterCopy)!=oldHash)throw new IOException("替换器副本校验失败。");
    });
    if(quitting)return;
    handoffRequested=true;
    var reservation=await Api(new{action="update-handoff",Install=new{Generation=expected.Generation,Version=u.LatestVersion,SHA256=u.SHA256,Force=force,Automatic=automatic}});
    if(reservation.Update==null||!reservation.Update.Handoff){
     handoffRequested=false;
     if(!automatic){
      pendingUserVersion=u.LatestVersion;
      requestedGeneration=expected.Generation;
      requestedHash=u.SHA256;
      waitingIdle=true;
     }
     applying=false;
     Render(reservation);
     return;
    }
    if(quitting||reservation.Generation!=expected.Generation){FailInstall("当前连接已变化，已取消本次更新。");return;}
    var startInfo=new ProcessStartInfo(updaterExe,"-update-apply \""+planPath+"\""){UseShellExecute=false,CreateNoWindow=true,WorkingDirectory=Path.GetDirectoryName(currentExe)};
    Process updater;
    try{updater=Process.Start(startInfo);}
    catch(Exception ex){
     FailInstall("无法启动更新程序："+ex.GetBaseException().Message);
     return;
    }
    if(updater==null){
     FailInstall("无法启动更新程序，请稍后重试。");
     return;
    }
    handedOff=true;
    quitting=true;
    Label("Message").Text="正在重启并应用更新…";
    Application.Current.Shutdown();
   }catch(Exception ex){
    if(!handedOff){
     FailInstall("准备更新失败："+ex.GetBaseException().Message);
    }
   }finally{
    if(!handedOff){
     if(handoffRequested)ResumeConnections();
     UpdateApplier.TryDelete(planPath);
     UpdateApplier.TryDelete(updaterExe);
     applying=false;
    }
   }
  }
  void FailInstall(string message){
   applying=false;
   autoInstallBlocked=true;
   autoInstallBlockedVersion=state.Update!=null?state.Update.LatestVersion:null;
   updateError=message;
   try{Label("Message").Text=message;}catch{}
   try{RenderUpdateView(state.Update);}catch{}
  }
  static string SafeUpdateName(string value){
   if(String.IsNullOrEmpty(value))return "unknown";
   var builder=new StringBuilder(value.Length);
   foreach(char c in value){
    if((c>='0'&&c<='9')||(c>='a'&&c<='z')||(c>='A'&&c<='Z')||c=='.'||c=='-'||c=='_')builder.Append(c);
    else builder.Append('_');
   }
   return builder.ToString();
  }
  static string[] RestartUpdateArguments(){
   string[] all=Environment.GetCommandLineArgs();
   if(all==null||all.Length<=1)return new string[0];
   string[] args=new string[all.Length-1];
   Array.Copy(all,1,args,0,args.Length);
   return args;
  }
  internal static bool AnotherUpdateInstanceRunning(string exePath){
   int me=Process.GetCurrentProcess().Id;
   string target;
   try{target=Path.GetFullPath(exePath);}catch{target=exePath;}
   Process[] list;
   try{list=Process.GetProcesses();}catch{return false;}
   foreach(var item in list){
    try{
     if(item.Id==me)continue;
     string file=null;
     try{file=item.MainModule.FileName;}catch{}
     if(String.IsNullOrEmpty(file))continue;
     try{file=Path.GetFullPath(file);}catch{}
     if(String.Equals(file,target,StringComparison.OrdinalIgnoreCase))return true;
    }catch{}finally{try{item.Dispose();}catch{}}
   }
   return false;
  }
  static string HashUpdateFile(string path){
   return UpdateApplier.HashFile(path);
  }
  // WPF 消息循环、托盘和本机引擎均已就绪即可，无需等待外网或飞牛登录。
  async Task ConfirmUpdateStartup(){
   if(String.IsNullOrEmpty(Environment.GetEnvironmentVariable("FNGATEWAY_UPDATE_TOKEN")))return;
   try{
    var reply=await Api(new{action="update-status"});
    if(quitting||(!testing&&tray==null)||reply.Update==null||!reply.Update.Enabled||reply.Update.CurrentVersion!=Program.GatewayVersion)return;
    SignalUpdateReady();
    // 成功结果在替换器确认进程仍然存活后才生成，首次启动也要能显示。
    for(int i=0;i<5&&!quitting;i++){
     await Task.Delay(1000);
     if(quitting)return;
     var refreshed=await Api(new{action="update-status"});
     var result=refreshed.Update==null?null:refreshed.Update.InstallResult;
     if(result==null||!result.ok||result.version!=Program.GatewayVersion)continue;
     if(state.Update!=null){state.Update.InstallResult=result;RenderUpdateView(state.Update);}
     break;
    }
   }catch{}
  }
  void SignalUpdateReady(){
   try{
    string token=Environment.GetEnvironmentVariable("FNGATEWAY_UPDATE_TOKEN");
    string ready=Environment.GetEnvironmentVariable("FNGATEWAY_UPDATE_READY");
    if(String.IsNullOrEmpty(token)||String.IsNullOrEmpty(ready))return;
    Environment.SetEnvironmentVariable("FNGATEWAY_UPDATE_TOKEN",null);
    Environment.SetEnvironmentVariable("FNGATEWAY_UPDATE_READY",null);
    string full=Path.GetFullPath(ready);
    string dir=Path.GetDirectoryName(full);
    if(!String.IsNullOrEmpty(dir))Directory.CreateDirectory(dir);
    string temp=full+"."+Guid.NewGuid().ToString("N")+".tmp";
    try{
     File.WriteAllText(temp,token,new UTF8Encoding(false));
     if(File.Exists(full))File.Replace(temp,full,null);
     else File.Move(temp,full);
    }finally{UpdateApplier.TryDelete(temp);}
   }catch(Exception){}
  }
 }

 // 独立运行的替换/回退器（-update-apply <plan>）。不创建 WPF 窗口，不读取引擎配置。
 public static class UpdateApplier {
  public static int Run(string planPath){
   UpdateApplyPlan plan=null;
   string planFile=null;
   try{
    if(String.IsNullOrEmpty(planPath))return 2;
    planFile=Path.GetFullPath(planPath);
    if(!File.Exists(planFile))return 2;
    var serializer=new JavaScriptSerializer();
    plan=serializer.Deserialize<UpdateApplyPlan>(File.ReadAllText(planFile,new UTF8Encoding(false)));
    string error=ValidatePlan(plan);
    if(error!=null){
     WriteResult(plan,false,false,"更新计划无效："+error);
     return 2;
    }
    return Apply(plan,planFile);
   }catch(Exception ex){
    WriteResult(plan,false,false,"更新失败："+ex.GetBaseException().Message);
    return 1;
   }
  }
  internal static string Preflight(string exe,string rollback,long newSize){
   var current=new FileInfo(exe);
   if(current.IsReadOnly)throw new IOException("程序文件只读，请先解除只读。");
   string root=Path.GetPathRoot(exe),other=Path.GetPathRoot(rollback);
   long local=Math.Max(newSize,current.Length),copies=checked(2*current.Length);
   if(String.Equals(root,other,StringComparison.OrdinalIgnoreCase))local=checked(local+copies);
   else if(new DriveInfo(other).AvailableFreeSpace<copies)throw new IOException("备份目录可用空间不足。");
   if(new DriveInfo(root).AvailableFreeSpace<local)throw new IOException("程序目录可用空间不足。");
   foreach(string dir in new[]{current.DirectoryName,rollback}){
    string probe=Path.Combine(dir,".gateway-probe-"+Guid.NewGuid().ToString("N"));
    using(var f=new FileStream(probe,FileMode.CreateNew,FileAccess.Write,FileShare.None,1,FileOptions.DeleteOnClose)){f.WriteByte(1);}
   }
   return HashFile(exe);
  }
  internal static void CleanOldFiles(string root){
   CleanOldFiles(root,"plans","apply-",".json");
   CleanOldFiles(root,"ready","",".json");
   CleanOldFiles(root,"updater","updater-",".exe");
  }
  static void CleanOldFiles(string root,string subdir,string prefix,string suffix){
   try{
    var dir=new DirectoryInfo(Path.Combine(root,subdir));
    if(!dir.Exists||(dir.Attributes&FileAttributes.ReparsePoint)!=0||(dir.Parent.Attributes&FileAttributes.ReparsePoint)!=0)return;
    var cutoff=DateTime.UtcNow.AddDays(-7);
    foreach(var file in dir.EnumerateFiles(prefix+"*"+suffix)){
     try{
      if(file.LastWriteTimeUtc>=cutoff||(file.Attributes&FileAttributes.ReparsePoint)!=0)continue;
      if(file.Name.Length!=prefix.Length+32+suffix.Length||!file.Name.StartsWith(prefix,StringComparison.Ordinal)||!file.Name.EndsWith(suffix,StringComparison.Ordinal))continue;
      string token=file.Name.Substring(prefix.Length,32);
      if(!IsHex(token))continue;
      string rollback=Path.Combine(root,"rollback");
      if(subdir=="plans"&&Directory.Exists(rollback)&&Directory.GetFiles(rollback,"FnGateway-*-"+token+".exe").Length>0)continue;
      file.Delete();
     }catch{}
    }
   }catch{}
  }
  internal static string HashFile(string path){
   using(var sha=SHA256.Create())
   using(var stream=File.OpenRead(path)){
    byte[] hash=sha.ComputeHash(stream);
    var builder=new StringBuilder(hash.Length*2);
    for(int i=0;i<hash.Length;i++)builder.Append(hash[i].ToString("x2",CultureInfo.InvariantCulture));
    return builder.ToString();
   }
  }
  internal static void TryDelete(string path){
   try{
    if(String.IsNullOrEmpty(path)||!File.Exists(path))return;
    var attributes=File.GetAttributes(path);
    if((attributes&FileAttributes.ReadOnly)!=0)File.SetAttributes(path,attributes&~FileAttributes.ReadOnly);
    File.Delete(path);
   }catch{}
  }
  static string ValidatePlan(UpdateApplyPlan plan){
   if(plan==null)return "无法解析更新计划";
   if(String.IsNullOrEmpty(plan.Token)||plan.Token.Length>128||!IsSafeToken(plan.Token))return "更新令牌无效";
   if(String.IsNullOrEmpty(plan.NewVersion)||plan.NewVersion.Length>64)return "新版本号无效";
   if(plan.OldPID<0)return "旧进程标识无效";
   string target,staged,backup,ready,result,error;
   if(!TryFullPath(plan.TargetPath,out target,out error))return "目标程序路径无效（"+error+"）";
   if(!TryFullPath(plan.StagedPath,out staged,out error))return "暂存安装包路径无效（"+error+"）";
   if(!TryFullPath(plan.BackupPath,out backup,out error))return "备份路径无效（"+error+"）";
   if(!TryFullPath(plan.ReadyFile,out ready,out error))return "就绪文件路径无效（"+error+"）";
   if(!TryFullPath(plan.ResultFile,out result,out error))return "结果文件路径无效（"+error+"）";
   if(!target.EndsWith(".exe",StringComparison.OrdinalIgnoreCase))return "目标程序不是可执行文件";
   if(!backup.EndsWith(".exe",StringComparison.OrdinalIgnoreCase))return "备份路径不是可执行文件";
   if(!ready.EndsWith(".json",StringComparison.OrdinalIgnoreCase))return "就绪文件路径无效";
   if(!result.EndsWith(".json",StringComparison.OrdinalIgnoreCase))return "结果文件路径无效";
   if(String.Equals(target,staged,StringComparison.OrdinalIgnoreCase)||String.Equals(target,backup,StringComparison.OrdinalIgnoreCase))return "更新路径冲突";
   if(String.Equals(ready,result,StringComparison.OrdinalIgnoreCase))return "结果路径冲突";
   if(String.IsNullOrEmpty(plan.ExpectedSHA256)||plan.ExpectedSHA256.Length!=64||!IsHex(plan.ExpectedSHA256))return "安装包摘要格式无效";
   if(String.IsNullOrEmpty(plan.OldSHA256)||plan.OldSHA256.Length!=64||!IsHex(plan.OldSHA256))return "原程序摘要格式无效";
   if(plan.ExpectedSize<=0)return "安装包大小无效";
   if(plan.WaitMS<=0)plan.WaitMS=30000;
   if(plan.WaitMS>300000)plan.WaitMS=300000;
   if(plan.Args==null)plan.Args=new string[0];
   plan.TargetPath=target;
   plan.StagedPath=staged;
   plan.BackupPath=backup;
   plan.ReadyFile=ready;
   plan.ResultFile=result;
   return null;
  }
  static bool IsSafeToken(string value){
   foreach(char c in value){
    if((c>='0'&&c<='9')||(c>='a'&&c<='z')||(c>='A'&&c<='Z')||c=='-'||c=='_')continue;
    return false;
   }
   return true;
  }
  static bool IsHex(string value){
   foreach(char c in value){
    if((c>='0'&&c<='9')||(c>='a'&&c<='f')||(c>='A'&&c<='F'))continue;
    return false;
   }
   return true;
  }
  static bool TryFullPath(string value,out string full,out string error){
   full=null;error=null;
   if(String.IsNullOrEmpty(value)||value.IndexOf('\0')>=0){error="为空";return false;}
   try{
    if(!Path.IsPathRooted(value)){error="不是绝对路径";return false;}
    full=Path.GetFullPath(value);
    if(String.IsNullOrEmpty(full)){error="为空";return false;}
    return true;
   }catch(Exception ex){error=ex.GetBaseException().Message;return false;}
  }
  static void EnsureDirectory(string dir){
   if(!String.IsNullOrEmpty(dir)&&!Directory.Exists(dir))Directory.CreateDirectory(dir);
  }
  static long NowUnix(){
   return (long)(DateTime.UtcNow-new DateTime(1970,1,1,0,0,0,DateTimeKind.Utc)).TotalSeconds;
  }
  static bool WriteResult(UpdateApplyPlan plan,bool ok,bool rolledBack,string message){
   if(plan==null||String.IsNullOrEmpty(plan.ResultFile))return false;
   string temp=null;
   try{
    if(!Path.IsPathRooted(plan.ResultFile))return false;
    string full=Path.GetFullPath(plan.ResultFile);
    EnsureDirectory(Path.GetDirectoryName(full));
    var outcome=new UpdateApplyResult{version=plan.NewVersion??"",ok=ok,rolledBack=rolledBack,message=message??"",time=NowUnix()};
    string payload=new JavaScriptSerializer().Serialize(outcome);
    temp=full+".tmp-"+Guid.NewGuid().ToString("N");
    File.WriteAllText(temp,payload,new UTF8Encoding(false));
    if(File.Exists(full))File.Replace(temp,full,null);
    else File.Move(temp,full);
    return true;
   }catch{return false;}
   finally{TryDelete(temp);}
  }
  static string QuoteArgument(string argument){
   if(argument==null)argument="";
   if(argument.Length>0&&argument.IndexOfAny(new[]{' ','\t','\n','\v','"'})<0)return argument;
   var builder=new StringBuilder();
   builder.Append('"');
   int backslashes=0;
   foreach(char c in argument){
    if(c=='\\'){backslashes++;continue;}
    if(c=='"'){
     builder.Append('\\',backslashes*2+1);
     builder.Append('"');
     backslashes=0;
     continue;
    }
    if(backslashes>0){builder.Append('\\',backslashes);backslashes=0;}
    builder.Append(c);
   }
   if(backslashes>0)builder.Append('\\',backslashes*2);
   builder.Append('"');
   return builder.ToString();
  }
  static string JoinArguments(string[] args){
   if(args==null||args.Length==0)return "";
   var parts=new string[args.Length];
   for(int i=0;i<args.Length;i++)parts[i]=QuoteArgument(args[i]);
   return String.Join(" ",parts);
  }
  static void KillChild(Process child){
   if(child==null)return;
   try{if(!child.HasExited){child.Kill();child.WaitForExit(5000);}}catch{}
   try{child.Dispose();}catch{}
  }
  static void RestartOriginal(UpdateApplyPlan plan,bool restored,string failure){
   if(plan.RestartOnRollback==false)return;
   try{
    if(Desktop.AnotherUpdateInstanceRunning(plan.TargetPath))return;
    if(!String.Equals(HashFile(plan.TargetPath),plan.OldSHA256,StringComparison.OrdinalIgnoreCase))throw new IOException("原程序摘要已变化。");
    var info=new ProcessStartInfo(plan.TargetPath,JoinArguments(plan.Args)){
     UseShellExecute=false,WorkingDirectory=Path.GetDirectoryName(plan.TargetPath)
    };
    using(var proc=Process.Start(info)){
     if(proc==null)throw new IOException("无法启动原程序。");
    }
   }catch(Exception ex){
    WriteResult(plan,false,restored,failure+" 自动重启原版本失败，请手动检查程序。"+ex.GetBaseException().Message);
   }
  }
  static int Apply(UpdateApplyPlan plan,string planFile){
   string target=plan.TargetPath,backup=plan.BackupPath,tempNew=target+".update-"+Guid.NewGuid().ToString("N");
   // 1. 等待旧版本退出（不强制结束未知进程）
   if(plan.OldPID>0){
    try{
     using(var old=Process.GetProcessById(plan.OldPID)){
      if(!old.WaitForExit(15000)){
       WriteResult(plan,false,false,"等待旧版本退出超时，未替换程序文件。");
       return 1;
      }
     }
    }catch(ArgumentException){}catch(Exception ex){
     WriteResult(plan,false,false,"无法确认旧版本是否退出，未替换程序文件："+ex.GetBaseException().Message);
     return 1;
    }
   }
   // 旧进程退出后，任何替换前失败都先记录，再尝试恢复原程序运行。
   string oldHash=plan.OldSHA256;
   bool copied=false;
   try{
    if(!File.Exists(plan.StagedPath))throw new IOException("安装包文件不存在。");
    if(new FileInfo(plan.StagedPath).Length!=plan.ExpectedSize)throw new IOException("安装包大小与预期不一致。");
    if(!String.Equals(HashFile(plan.StagedPath),plan.ExpectedSHA256,StringComparison.OrdinalIgnoreCase))throw new IOException("安装包校验失败（SHA-256 不一致）。");
    if(Desktop.AnotherUpdateInstanceRunning(target))throw new IOException("仍有实例正在使用原程序。");
    if(!String.Equals(HashFile(target),oldHash,StringComparison.OrdinalIgnoreCase))throw new IOException("原程序已改变。");
    if(new FileInfo(target).IsReadOnly)throw new IOException("目标程序只读。");
    EnsureDirectory(Path.GetDirectoryName(backup));
    File.Copy(target,backup,false);
    copied=true;
    if(!String.Equals(HashFile(backup),oldHash,StringComparison.OrdinalIgnoreCase))throw new IOException("备份文件校验失败。");
    File.Copy(plan.StagedPath,tempNew,false);
    if(new FileInfo(tempNew).Length!=plan.ExpectedSize||!String.Equals(HashFile(tempNew),plan.ExpectedSHA256,StringComparison.OrdinalIgnoreCase))throw new IOException("临时安装包复验失败。");
    if(File.Exists(plan.ReadyFile))TryDeleteStrict(plan.ReadyFile);
    File.Replace(tempNew,target,null);
   }catch(Exception ex){
    TryDelete(tempNew);
    bool intact=false;
    try{intact=String.Equals(HashFile(target),oldHash,StringComparison.OrdinalIgnoreCase);}catch{}
    if(copied&&intact)TryDelete(backup);
    string message="未完成程序替换。"+ex.GetBaseException().Message;
    if(copied&&!intact)message+=" 备份保留在 "+backup+"。";
    WriteResult(plan,false,false,message);
    if(intact)RestartOriginal(plan,false,message);
    return 1;
   }
   // 6. 启动新版本并等待就绪文件
   Process child=null;
   string failure=null;
   try{
    var startInfo=new ProcessStartInfo(target);
    startInfo.Arguments=JoinArguments(plan.Args);
    startInfo.UseShellExecute=false;
    startInfo.WorkingDirectory=Path.GetDirectoryName(target);
    startInfo.EnvironmentVariables["FNGATEWAY_UPDATE_TOKEN"]=plan.Token;
    startInfo.EnvironmentVariables["FNGATEWAY_UPDATE_READY"]=plan.ReadyFile;
    child=Process.Start(startInfo);
    if(child==null)failure="无法启动新版本程序。";
   }catch(Exception ex){failure="无法启动新版本程序："+ex.GetBaseException().Message;}
   if(failure==null){
    var watch=Stopwatch.StartNew();
    while(true){
     bool ready=false;
     if(File.Exists(plan.ReadyFile)){
      try{
       string content=File.ReadAllText(plan.ReadyFile,new UTF8Encoding(false));
       content=content.Replace("\uFEFF","").Trim();
       if(String.Equals(content,plan.Token,StringComparison.Ordinal))ready=true;
      }catch(IOException){}catch(UnauthorizedAccessException){}
     }
     bool exited=false;
     try{
      exited=child.HasExited;
      if(ready&&!exited){
       // 防止写入就绪文件后立即崩溃被当作成功。
       exited=child.WaitForExit(600);
       if(!exited)break;
      }
     }catch{failure="无法确认新版本进程状态。";break;}
     if(exited){
      int code=-1;
      try{code=child.ExitCode;}catch{}
      failure="新版本启动后立即退出（退出码 "+code+"）。";
      break;
     }
     if(watch.ElapsedMilliseconds>=plan.WaitMS){
      failure="新版本未能在限定时间内正常启动。";
      break;
     }
     Thread.Sleep(200);
    }
   }
   if(failure==null){
    bool recorded=WriteResult(plan,true,false,"");
    try{if(child!=null)child.Dispose();}catch{}
    TryDelete(plan.ReadyFile);
    if(recorded){TryDelete(plan.BackupPath);TryDelete(planFile);}
    return 0;
   }
   // 7. 失败/超时：结束未就绪的新进程，恢复旧版本
   KillChild(child);
   bool restored=false;
   string restoreError=null;
   try{
    if(!File.Exists(backup))throw new IOException("找不到备份文件。");
    File.Copy(backup,tempNew,false);
    if(!String.Equals(HashFile(tempNew),oldHash,StringComparison.OrdinalIgnoreCase))throw new IOException("恢复副本校验失败。");
    if(File.Exists(target))File.Replace(tempNew,target,null);
    else File.Move(tempNew,target);
    if(!String.Equals(HashFile(target),oldHash,StringComparison.OrdinalIgnoreCase))throw new IOException("恢复后的程序文件校验失败。");
    restored=true;
   }catch(Exception ex){restoreError=ex.GetBaseException().Message;}
   if(!restored){
    TryDelete(tempNew);
    WriteResult(plan,false,false,"更新失败且恢复原版本失败："+failure+" 备份文件保留在 "+backup+"。恢复错误："+restoreError);
    return 3;
   }
   string rollbackMessage=failure;
   WriteResult(plan,false,true,rollbackMessage);
   TryDelete(plan.ReadyFile);
   TryDelete(backup);
   TryDelete(planFile);
   RestartOriginal(plan,true,rollbackMessage);
   return 0;
  }
  static void TryDeleteStrict(string path){
   if(String.IsNullOrEmpty(path)||!File.Exists(path))return;
   var attributes=File.GetAttributes(path);
   if((attributes&FileAttributes.ReadOnly)!=0)File.SetAttributes(path,attributes&~FileAttributes.ReadOnly);
   File.Delete(path);
  }
 }
}
