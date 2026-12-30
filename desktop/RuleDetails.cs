using System;
using System.Windows;
using System.Windows.Controls;
using System.Diagnostics;
using Forms = System.Windows.Forms;

namespace FnGit {
 internal partial class Desktop {
  static string Stamp(long seconds){
   return seconds>0?new DateTime(1970,1,1,0,0,0,DateTimeKind.Utc).AddSeconds(seconds).ToLocalTime().ToString("yyyy-MM-dd HH:mm"):"";
  }
  static string Expiry(long seconds){return seconds>0?"至 "+Stamp(seconds):"长期有效";}
  static string Amount(long bytes){
   double n=bytes;int i=0;
   while(n>=1024&&i<4){n/=1024;i++;}
   return n.ToString("0.#")+" "+new[]{"B","KiB","MiB","GiB","TiB"}[i];
  }
  static bool Pinned(Forward item){return item.Info!=null&&item.Info.Pinned;}
  static string Reach(Forward item){
   if(!item.Online&&item.Info!=null&&item.Info.Reach=="offline")return "离线或已暂停";
   if(!item.Online)return item.Local&&!item.Enabled||item.Info!=null&&item.Info.Reach=="paused"?"已暂停":"离线";
   string v=item.Info==null?"":item.Info.Reach;
   switch(v){
    case "tcp":return "端口可达";
    case "down":return "未响应";
    case "unknown":return "状态未知";
    case "checking":return "检查中";
    default:return !String.IsNullOrEmpty(v)?v:"已发布";
   }
  }
  static bool Matches(string query,params string[] fields){
   return String.Join(" ",fields).IndexOf(query,StringComparison.OrdinalIgnoreCase)>=0;
  }
  void RuleDetails(Forward item,long gen){
   var rate=new TextBox{Text=item.Info.Limit.ToString(),MaxLength=7,Style=(Style)main.FindResource(typeof(TextBox))};
   var meter=new TextBlock{Foreground=Color("#2E527B"),LineHeight=23,TextWrapping=TextWrapping.Wrap,Margin=new Thickness(12)};
   var view=new StackPanel();
   view.Children.Add(new TextBlock{Text="独立限速（KiB/s）",FontWeight=FontWeights.SemiBold,Margin=new Thickness(0,12,0,6)});
   view.Children.Add(rate);
   view.Children.Add(new TextBlock{Text="填 0 取消限制，最小 16。收发分别限速，所有访问者共享。",Style=(Style)main.FindResource("tip")});
   view.Children.Add(new Border{Background=Color("#F2F6FD"),CornerRadius=new CornerRadius(9),Child=meter});
   Action update=()=>{
    var row=Array.Find(state.Forwards??new Forward[0],f=>f.ID==item.ID);
    if(gen!=state.Generation||row==null||!row.Online||row.Info==null||row.Info.Usage==null){meter.Text="连接已变化，请关闭后刷新。";return;}
    var u=row.Info.Usage;
    meter.Text=Reach(row)+(row.Info.Checked>0?"   ·   检查于 "+Stamp(row.Info.Checked):"")+
     "\n发出 "+Amount(u.SendSpeed)+"/s    收到 "+Amount(u.ReceiveSpeed)+"/s"+
     "\n今日发出 "+Amount(u.Sent)+"    收到 "+Amount(u.Received)+
     "\n当前 "+u.Active+" 个连接    今日 "+u.Requests+" 次访问"+
     "\n最近访问  "+(u.Last==0?"暂无记录":Stamp(u.Last));
   };
   var refresh=new System.Windows.Threading.DispatcherTimer{Interval=TimeSpan.FromSeconds(2)};
   refresh.Tick+=(s,e)=>update();update();refresh.Start();
   try{
    InputWindow("连接详情","修改名称会保留固定地址和已有分享。","连接名称",item.Name,"保存",async(win,v)=>{
     if(v.Length==0)throw new Exception("请填写连接名称。");
     int limit;
     if(!int.TryParse(rate.Text,out limit)||limit<0||limit>1048576||limit>0&&limit<16)throw new Exception("限速请填 0 或 16 至 1048576 之间的整数。");
     if(v==item.Name&&limit==item.Info.Limit)return;
     Render(await Api(new{action="settings",ID=item.ID,Generation=gen,Name=v==item.Name?"":v,Rate=limit==item.Info.Limit?(int?)null:limit}));
    },view);
   }finally{refresh.Stop();}
  }
  void WireFavoriteMenu(){
   var menu=tray.ContextMenu.MenuItems.Add("常用连接");
   tray.ContextMenu.Popup+=(s,e)=>FillFavorites(menu);
  }
  void FillFavorites(Forms.MenuItem menu){
   menu.MenuItems.Clear();
   long gen=state.Generation;
   foreach(var row in state.Forwards??new Forward[0]){
    var item=row;
    if(!state.Online||!item.Online||!Pinned(item))continue;
    string action=item.TCP?(item.Bound?"复制地址":"查看映射"):"打开网页";
    menu.MenuItems.Add(item.Name.Replace("&","&&")+"    "+action,(s,e)=>{
     if(!state.Online||state.Generation!=gen)return;
     var current=Array.Find(state.Forwards??new Forward[0],v=>v.ID==item.ID&&v.Online&&Pinned(v));
     if(current==null)return;
     if(current.TCP&&current.Bound){Copy("127.0.0.1:"+current.MappedPort);return;}
     if(!current.TCP&&ValidWebsite(current)){
      try{Process.Start(new ProcessStartInfo(current.WebURL){UseShellExecute=true});return;}catch{}
     }
     Show();Select("Map");portTab=String.IsNullOrEmpty(current.SharedBy)?"Mine":"Received";Box("PortSearch").Text=current.Name;RenderPorts(state);
    });
   }
   if(menu.MenuItems.Count==0)menu.MenuItems.Add(state.Online?"请先在连接菜单中置顶":"请先连接飞牛").Enabled=false;
  }
 }
}
