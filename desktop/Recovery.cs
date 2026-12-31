using System;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Windows;

namespace FnGit {
 // 每个页面独立计算失败次数，上一页的失败不影响新配对。
 internal sealed class LoginProbe {
  DateTime invalidSince;
  public bool Navigating,Failed,Stopped,BrowserLost;
  public DateTime Next,Offline;
  int failures;
  public void Loaded(bool ok,DateTime now){
   Navigating=false;Failed=!ok;
   if(ok){failures=0;Next=DateTime.MinValue;return;}
   Next=now.AddSeconds(Math.Min(300,5*(1<<Math.Min(failures++,6))));
  }
  public bool Expired(bool invalid,DateTime now){
   // 飞牛首页跳转时同一秒可能完成多次导航。给官方登录续期留出时间。
   if(!invalid){invalidSince=DateTime.MinValue;return false;}
   if(invalidSince==DateTime.MinValue||now<invalidSince)invalidSince=now;
   return now-invalidSince>=TimeSpan.FromSeconds(4);
  }
  public bool Stranded(DateTime now,bool idle){
   // 留出原页面的 30 秒握手时间。已明确停止重试的页面可以更早恢复。
   return !Stopped&&Offline!=DateTime.MinValue&&now-Offline>=TimeSpan.FromSeconds(idle?8:36);
  }
  public bool Due(DateTime now,bool online,bool bridge){
   if(online)Offline=DateTime.MinValue;
   else if(Offline==DateTime.MinValue){Offline=now;if(!Failed)Next=now;}
   if(Stopped||Navigating||now<Next)return false;
   Next=now.AddSeconds(online?90:bridge?4:2);
   return true;
  }
 }

 internal partial class Desktop {
  string pinnedUID="",pinnedProfile="";
  bool recovering;
  DateTime nextRecovery,refreshAfter;
  int attempts;
  // 默认端口沿用原目录，其他实例独立保存登录，避免互相清除或切换账号。
  string LoginHome{get{return !Program.Unified||port==19560?Program.Home:Path.Combine(Program.Home,"instances",port.ToString());}}
  string addressFile{get{return Path.Combine(LoginHome,"device.txt");}}
  static void ReplaceText(string path,string[] values){
   string tmp=path+"."+Guid.NewGuid().ToString("N");
   try{
    File.WriteAllLines(tmp,values);
    if(File.Exists(path))File.Replace(tmp,path,null);
    else File.Move(tmp,path);
   }finally{if(File.Exists(tmp))File.Delete(tmp);}
  }
  void Remember(Reply s){
   if(Program.Unified){
    if(!s.Ready||String.IsNullOrEmpty(s.Profile)||String.IsNullOrEmpty(s.AccountID))return;
    pinnedUID=s.AccountID;pinnedProfile=s.Profile;
   }
   ReplaceText(addressFile,new[]{entry});
   ReplaceText(profileFile,Program.Unified?new[]{entry,s.Origin,pinnedUID,pinnedProfile}:new[]{entry,s.Origin});
  }
  bool LoadConnection(){
   if(!File.Exists(profileFile))return false;
   var last=File.ReadAllLines(profileFile);
   if(last.Length==4&&Program.Unified){
    if(!Regex.IsMatch(last[2],@"^[1-9][0-9]{0,9}$")||!Regex.IsMatch(last[3],@"^[A-Z2-7]{26}$"))return false;
   }else if(last.Length!=2)return false;
   if(String.IsNullOrWhiteSpace(last[0])||last[0]!=Box("Address").Text||String.IsNullOrWhiteSpace(last[1]))return false;
   device=last[1];
   if(last.Length==4){pinnedUID=last[2];pinnedProfile=last[3];}
   return true;
  }
  async Task ResumeConnection(){
   if(!Program.Unified){await Connect();return;}
   // FN Connect 短地址可能被重新分配。自动恢复只使用上次配对成功的设备地址。
   string host=(await Api(new{action="validate",url=device})).Origin;
   if(host!=device)throw new Exception("设备地址已变化，请重新确认。");
   entry=Box("Address").Text.Trim();
   login=await Web(null,host+"/","登录飞牛 · 登录后将自动连接",false,true);
   Render(state);
  }
  async Task ReplacePairing(Window source,long generation,LoginProbe probe){
   // 打开登录页期间原通道可能自行恢复，撤销旧配对前由引擎再次核对。
   await ResumeConnection();
   var fresh=login;
   try{
    if(quitting||session!=source||fresh==null||probe!=null&&probe.Stopped)return;
    var released=await Api(new{action="retire-pairing",Generation=generation,url=device});
    CloseSession();
    Render(released);
    fresh=null;
   }finally{if(fresh!=null&&login==fresh)fresh.Close();}
  }
  async Task Recover(Window source,LoginProbe probe){
   if(busy||quitting||recovering||session!=source||login!=null||state.Online||state.IdentityChanged||
      probe.Stopped||DateTime.UtcNow<nextRecovery)return;
   await Guard(async()=>{
    if(session!=source||probe.Stopped||state.IdentityChanged)return;
    var latest=await Api(new{action="status"});
    if(latest.Online||latest.IdentityChanged||latest.Generation!=state.Generation||probe.Stopped){Render(latest);return;}
    // 短时中断由原配对页处理。重试停止或反复收到 401 才重新进入官方页面。
    recovering=true;
    nextRecovery=DateTime.UtcNow.AddSeconds(Math.Min(300,30*(1<<Math.Min(attempts++,4))));
    try{
     await ReplacePairing(source,latest.Generation,probe);
    }finally{recovering=false;}
   });
  }
  async Task ReopenLogin(Window source,LoginProbe probe,string url){
   if(quitting||busy||login!=source||probe.Stopped)return;
   await Guard(async()=>{
    if(login!=source)return;
    bool wasVisible=source.IsVisible;
    recovering=!wasVisible;
    try{
     var fresh=await Web(null,url,"登录飞牛 · 登录后将自动连接",false,true);
     if(login!=source){fresh.Close();return;}
     login=fresh;source.Close();Render(state);
    }finally{recovering=false;}
   });
  }
  void TestRecovery(){
   var p=new LoginProbe();
   var now=new DateTime(2026,1,1,0,0,0,DateTimeKind.Utc);
   if(p.Expired(true,now)||p.Expired(true,now.AddMilliseconds(250))||p.Expired(true,now.AddSeconds(3)))
    throw new Exception("快速跳转时不能立即判定登录过期");
   if(p.Expired(false,now.AddSeconds(4))||p.Expired(true,now.AddSeconds(5))||
      !p.Expired(true,now.AddSeconds(9))||p.Expired(false,now.AddSeconds(10)))
    throw new Exception("失效确认应忽略一次异常，并在收到其他结果后重新计时");
   foreach(int seconds in new[]{5,10,20,40,80,160,300,300}){
    p.Loaded(false,now);
    if(p.Due(now.AddSeconds(seconds-1),false,false)||!p.Due(now.AddSeconds(seconds),false,false))
     throw new Exception("断网等待间隔异常");
    now=now.AddSeconds(seconds);
   }
   p.Loaded(true,now);
   if(!p.Due(now,true,true)||p.Due(now.AddSeconds(2),true,true)||!p.Due(now.AddSeconds(4),false,true))
    throw new Exception("通道断线后未提前检查登录");
   if(p.Stranded(now.AddSeconds(11),true)||!p.Stranded(now.AddSeconds(12),true)||
      p.Stranded(now.AddSeconds(39),false)||!p.Stranded(now.AddSeconds(40),false))
    throw new Exception("重建配对窗口时机异常");
   p.Stopped=true;
   if(p.Due(now.AddDays(1),false,true)||p.Stranded(now.AddDays(1),true))throw new Exception("已停止的会话不能重启");
   string addr="https://gateway.example";
   Box("Address").Text=addr;
   ReplaceText(profileFile,new[]{addr,addr});
   if(!LoadConnection())throw new Exception("未识别旧版两行记录");
   ReplaceText(profileFile,new[]{addr,addr,"1000"});
   if(LoadConnection())throw new Exception("错误接受截断的账号记录");
   ReplaceText(profileFile,new[]{addr,addr,"1000","invalid"});
   if(LoadConnection())throw new Exception("错误接受损坏的账号记录");
   File.Delete(profileFile);
   Box("Address").Clear();device="";
  }
  bool PendingLinks(Reply s){
   return Program.Unified&&s.Online&&(!s.Ready||Array.Exists(s.Forwards??new Forward[0],v=>v.Local&&v.Enabled&&!v.Online));
  }
 }
}
