using System;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;

namespace FnGit {
 public class Forward {
  public string ID, Name, Target, URL;
  public bool Enabled, Local, Online;
  public long Requests;
 }
 internal partial class Desktop {
  string forwardSnapshot,probeId,probeReport;
  long probeGeneration;
  async Task CheckService(Forward item,bool models){
   probeGeneration=state.Generation;
   probeId=item.ID;
   probeReport="正在通过飞牛检测服务…";
   forwardSnapshot=null;
   RenderForwards(state);
   try{
    var reply=await Api(new{action="forward-probe",ID=item.ID,Models=models});
    probeReport=reply.Report;
   }catch{probeReport="检测中断，请检查连接。";}
   forwardSnapshot=null;
   RenderForwards(state);
  }
  int refreshTicks;
  bool InForwards { get {return Find<StackPanel>("MapPage").Visibility==Visibility.Visible;} }
  Button RowButton(string caption,Action action){
   var b=new Button{Content=caption,MinHeight=29,Padding=new Thickness(10,3,10,3),Margin=new Thickness(7,0,0,0),FontSize=13};
   b.Click+=(s,e)=>action();return b;
  }
  void RenderForwards(Reply s){
   if(!s.Online||s.Generation!=probeGeneration||!Array.Exists(s.Forwards??new Forward[0],f=>f.Online&&f.ID==probeId))probeId=null;
   B("AddForward").IsEnabled=s.Online&&s.Ready;
   B("ReloadLinks").IsEnabled=s.Online;
   Label("ForwardWarning").Text=s.Warning??"";
   Visible("ForwardWarning",!String.IsNullOrEmpty(s.Warning));
   int scope=Find<ComboBox>("ServiceFilter").SelectedIndex;
   string key=scope.ToString()+s.Online.ToString()+json.Serialize(s.Forwards);
   if(forwardSnapshot==key)return;
   forwardSnapshot=key;
   var rows=Find<StackPanel>("ForwardRows");rows.Children.Clear();
   var all=s.Forwards??new Forward[0];
   if(scope>0)all=Array.FindAll(all,row=>scope==1?row.Local:scope==2?!row.Local:row.Local&&!row.Enabled);
   int online=Array.FindAll(all,row=>row.Online).Length;
   Label("ServiceCount").Text="我的链接   "+all.Length+"    ·    "+online+" 在线";
   if(all.Length==0){
    rows.Children.Add(new Border{Style=(Style)main.FindResource("card"),Child=new TextBlock{
     Text=scope>0?"没有符合筛选条件的链接。":s.Online?"还没有链接。在上方添加本机服务，或等待另一台电脑上线。":"登录后，已保存的链接和其他电脑的在线服务会显示在这里。",
     TextWrapping=TextWrapping.Wrap,Foreground=Color("#53677E"),Margin=new Thickness(0,18,0,18),HorizontalAlignment=HorizontalAlignment.Center}});
   }
   foreach(var item in all){
    var lines=new StackPanel();
    var header=new DockPanel();
    var ops=new StackPanel{Orientation=Orientation.Horizontal};
    DockPanel.SetDock(ops,Dock.Right);header.Children.Add(ops);
    if(item.Online){
     var check=RowButton("检测 HTTP",async()=>await Guard(()=>CheckService(item,false)));
     check.ToolTip="通过飞牛请求 HEAD /，不跟随跳转";
     ops.Children.Add(check);
     var models=RowButton("检测模型",async()=>await Guard(()=>CheckService(item,true)));
     models.ToolTip="读取 /v1/models，不发送密钥或聊天内容";
     ops.Children.Add(models);
    }
    if(item.Local){
     ops.Children.Add(RowButton(item.Enabled?"暂停":"启用",async()=>await Guard(async()=>{
      Render(await Api(new{action="forward-toggle",id=item.ID,enabled=!item.Enabled}));
     })));
     var remove=RowButton("删除",async()=>{
      if(MessageBox.Show("删除「"+item.Name+"」后，这条固定链接将失效。确定删除？","删除链接",MessageBoxButton.YesNo,MessageBoxImage.Question)!=MessageBoxResult.Yes)return;
      await Guard(async()=>Render(await Api(new{action="forward-delete",id=item.ID})));
     });
     remove.Foreground=Color("#B4232D");ops.Children.Add(remove);
    }
    var badge=new TextBlock{Text=item.Online?"●  已发布":item.Enabled?"●  等待连接":"●  已暂停",FontSize=12,Foreground=Color(item.Online?"#08785E":"#66758B"),VerticalAlignment=VerticalAlignment.Center,Margin=new Thickness(0,0,14,0)};
    DockPanel.SetDock(badge,Dock.Left);header.Children.Add(badge);
    header.Children.Add(new TextBlock{Text=item.Name,ToolTip=item.Name,FontWeight=FontWeights.SemiBold,FontSize=15,VerticalAlignment=VerticalAlignment.Center,TextTrimming=TextTrimming.CharacterEllipsis});
    lines.Children.Add(header);
    lines.Children.Add(new TextBlock{Text=item.Local?"本机  ·  "+item.Target+"     "+item.Requests+" 次请求":"来自另一台电脑  ·  同一飞牛账号",FontSize=12,Foreground=Color("#596C82"),Margin=new Thickness(0,3,0,8)});
    var address=new DockPanel();
    var model=RowButton("复制 /v1",()=>Copy(item.URL.TrimEnd('/')+"/v1"));
    model.ToolTip="复制 OpenAI 兼容客户端的 Base URL";
    DockPanel.SetDock(model,Dock.Right);address.Children.Add(model);
    var copy=RowButton("复制链接",()=>Copy(item.URL));copy.Background=Color("#E5F7F1");copy.Foreground=Color("#006849");
    DockPanel.SetDock(copy,Dock.Right);address.Children.Add(copy);
    address.Children.Add(new TextBox{Text=item.URL,IsReadOnly=true,MinHeight=32,FontFamily=new FontFamily("Consolas"),FontSize=13,Padding=new Thickness(7,4,7,4),VerticalContentAlignment=VerticalAlignment.Center,ToolTip=item.URL});
    lines.Children.Add(address);
    if(item.ID==probeId)lines.Children.Add(new TextBlock{Text=probeReport,TextWrapping=TextWrapping.Wrap,FontSize=13,Foreground=Color("#34537A"),Margin=new Thickness(0,9,0,0)});
    rows.Children.Add(new Border{Style=(Style)main.FindResource("card"),Child=lines,Padding=new Thickness(18,11,18,13),Margin=new Thickness(0,0,0,9)});
   }
  }
  async Task RefreshLinks(){Render(await Api(new{action="forward-list"}));}
  void WireForwards(){
   B("MapNav").Click+=async(s,e)=>{Select("Map");if(state.Online)await Guard(RefreshLinks);};
   Find<ComboBox>("ServiceFilter").SelectionChanged+=(s,e)=>RenderForwards(state);
   On("ReloadLinks",RefreshLinks);
   Func<Task> add=async()=>{
    if(!B("AddForward").IsEnabled)return;
    var reply=await Api(new{action="forward-add",target=Box("Target").Text,name=Box("ServiceName").Text});
    Render(reply);Box("ServiceName").Clear();Box("Target").Clear();
    Label("Message").Text=String.IsNullOrEmpty(reply.Warning)?"固定链接已保存，另一台电脑可直接复制使用。":"链接已保存，请查看列表提示。";
   };
   On("AddForward",add);
   foreach(string field in new[]{"Target","ServiceName"})Box(field).KeyDown+=async(s,e)=>{
    if(e.Key==System.Windows.Input.Key.Enter){e.Handled=true;await Guard(add);}
   };
   Box("Target").GotKeyboardFocus+=(s,e)=>Box("Target").SelectAll();
  }
 }
}
