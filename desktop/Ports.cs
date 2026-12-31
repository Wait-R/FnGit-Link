using System;
using System.Threading.Tasks;
using System.Text.RegularExpressions;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Media;
using System.Diagnostics;
using System.Linq;

namespace FnGit {
 public class Permission { public string ID,Source,Name,Recipient,User; public long Expires; }
 internal partial class Desktop {
  StackPanel portView;
  string portTab="Mine";
  static readonly string[] portTabs={"Mine","Received","Sent","Mapped"};

  void PortPreview(){
   var text=Box("Target").Text.Trim().Replace('：',':');
   Visible("ExamplePort",text=="");
   Visible("ExampleName",Box("ServiceName").Text=="");
   var match=Regex.Match(text,@"^(?:([0-9]{1,5})(?:[ \t]*:[ \t]*([0-9]{1,5}))?|(?:http://)?(?:127\.0\.0\.1|localhost):([0-9]{1,5})(?:/v1)?/?)$",RegexOptions.IgnoreCase|RegexOptions.CultureInvariant);
   bool docker=match.Groups[2].Success;
   int host=match.Success?int.Parse(match.Groups[1].Value+match.Groups[3].Value):0;
   int inner=docker?int.Parse(match.Groups[2].Value):0;
   string error="";
   if(!match.Success)error="请输入本机端口、Docker 映射或本机地址，例如 127.0.0.1:8080。";
   else if(host<1||host>65535)error=(docker?"左侧宿主机":"本机")+"端口应在 1 至 65535 之间。";
   else if(docker&&(inner<1||inner>65535))error="右侧容器端口应在 1 至 65535 之间。";
   else if(host==port)error="端口 "+host+" 正由网关使用，请填写服务的本机端口。";
   B("AddForward").IsEnabled=state.Ready&&error=="";
   string desc=Find<ComboBox>("Kind").SelectedIndex==1?"访问电脑需要映射本机端口。":"访问电脑可直接打开网页。";
   Label("MapHint").Foreground=Color(text!=""&&error!=""?"#B42318":"#5C7089");
   Label("MapHint").Text=text==""?"输入电脑上的端口，或粘贴 8080:80 这样的映射，使用左侧端口。":
    error!=""?error:"将转发 127.0.0.1:"+host+(docker?"，采用左侧宿主机端口。":"。")+desc;
  }
  void WirePorts(){
   main.LocationChanged+=(s,e)=>ClosePortMenu();
   main.SizeChanged+=(s,e)=>ClosePortMenu();
   main.StateChanged+=(s,e)=>ClosePortMenu();
   portView.IsVisibleChanged+=(s,e)=>{if(!portView.IsVisible)ClosePortMenu();};
   B("MapNav").Click+=async(s,e)=>{Select("Map");if(state.Online)await Guard(RefreshLinks);};
   On("ReloadLinks",RefreshLinks);
   Box("PortSearch").TextChanged+=(s,e)=>RenderPorts(state);
   B("ClearSearch").Click+=(s,e)=>Box("PortSearch").Clear();
   B("CopyAccount").Click+=(s,e)=>{if(state.Ready&&!String.IsNullOrEmpty(state.AccountID))Copy("#"+state.AccountID);};
   foreach(var name in portTabs){
    string tab=name;
    B(tab).Click+=(s,e)=>{portTab=tab;RenderPorts(state);};
   }
   Func<Task> add=async()=>{
    if(!B("AddForward").IsEnabled)return;
    var response=await Api(new{action="forward-add",target=Box("Target").Text,name=Box("ServiceName").Text,TCP=Find<ComboBox>("Kind").SelectedIndex==1});
    portTab="Mine";Box("PortSearch").Clear();Render(response);Box("Target").Clear();Box("ServiceName").Clear();
    Label("Message").Text=String.IsNullOrEmpty(response.Warning)?"已保存，仅当前账号可用。点击「分享」可授权给其他账号。":response.Warning;
   };
   On("AddForward",add);
   foreach(var field in new[]{"Target","ServiceName"}){
    Box(field).TextChanged+=(s,e)=>PortPreview();
    Box(field).KeyDown+=async(s,e)=>{if(e.Key==System.Windows.Input.Key.Enter){e.Handled=true;await Guard(add);}};
   }
   Find<ComboBox>("Kind").SelectionChanged+=(s,e)=>PortPreview();
   B("AccountInfo").Click+=(s,e)=>{
    if(!state.Ready)return;
    long gen=state.Generation;
    string list=String.Join("\n",Array.ConvertAll(state.Devices??new GatewayDevice[0],v=>v.Name+"  ·  "+v.Services+" 个端口"));
    Button clear=null;
    if(state.ExtensionCount>0||state.ExtensionError){
     clear=PortAction("清除本机扩展授权"+(state.ExtensionError?"":"  ·  "+state.ExtensionCount+" 条"),async()=>{
      if(MessageBox.Show(Window.GetWindow(clear),"清除当前账号在本机的所有浏览器扩展授权？进行中的扩展请求将中断。其他电脑不受影响。","清除扩展授权",MessageBoxButton.YesNo,MessageBoxImage.Question,MessageBoxResult.No)!=MessageBoxResult.Yes)return;
      try{Render(await Api(new{action="extensions-clear",Generation=gen}));clear.IsEnabled=false;clear.Content="扩展授权已清除";}
      catch(Exception ex){MessageBox.Show(Window.GetWindow(clear),ex.GetBaseException().Message);}
     });
     clear.Margin=new Thickness(0,16,0,0);clear.HorizontalAlignment=HorizontalAlignment.Left;
    }
    InputWindow("账号与设备","飞牛账号  "+state.Username+"     收件号  #"+state.AccountID+"\n可以让对方用账号名或收件号分享。\n\n"+list,"本机名称",state.DeviceName,"保存",async (win,v)=>Render(await Api(new{action="device-name",Generation=gen,Name=v})),clear);
   };
   PortPreview();
  }

  void InputWindow(string title,string hint,string label,string value,string ok,Func<Window,string,Task> submit,FrameworkElement extra=null){
   var box=new StackPanel{Margin=new Thickness(24)};
   var win=new Window{Owner=main,Title=title,Background=Color("#FFFFFF"),Width=435,MaxHeight=650,SizeToContent=SizeToContent.Height,ResizeMode=ResizeMode.NoResize,WindowStartupLocation=WindowStartupLocation.CenterOwner,FontFamily=main.FontFamily,FontSize=14,Content=new ScrollViewer{Content=box,VerticalScrollBarVisibility=ScrollBarVisibility.Auto}};
   box.Children.Add(new TextBlock{Text=hint,Foreground=Color("#4A6079"),TextWrapping=TextWrapping.Wrap,LineHeight=23});
   box.Children.Add(new TextBlock{Text=label,Margin=new Thickness(0,18,0,7),FontWeight=FontWeights.SemiBold});
   var input=new TextBox{Text=value??"",MaxLength=100,Style=(Style)main.FindResource(typeof(TextBox))};
   box.Children.Add(input);
   if(extra!=null)box.Children.Add(extra);
   var error=new TextBlock{Foreground=Color("#B42837"),TextWrapping=TextWrapping.Wrap,Margin=new Thickness(0,7,0,12)};
   box.Children.Add(error);
   var actions=new StackPanel{Orientation=Orientation.Horizontal,HorizontalAlignment=HorizontalAlignment.Right};
   var cancel=new Button{Content="取消",IsCancel=true,Style=(Style)main.FindResource(typeof(Button))};
   var save=new Button{Content=ok,Style=(Style)main.FindResource("action"),Margin=new Thickness(10,0,0,0),IsDefault=true};
   actions.Children.Add(cancel);actions.Children.Add(save);box.Children.Add(actions);
   save.Click+=async(s,e)=>{
    save.IsEnabled=false;cancel.IsEnabled=false;
    try{await submit(win,input.Text.Trim());if(win.IsVisible)win.DialogResult=true;}
    catch(Exception ex){error.Text=ex.GetBaseException().Message;}
    finally{save.IsEnabled=cancel.IsEnabled=true;}
   };
   win.Loaded+=(s,e)=>{input.Focus();input.SelectAll();};win.ShowDialog();
  }

  static string ExtensionId(string value){
   var id=Regex.Match(value.Trim(),@"\A(?:chrome-extension://)?([a-p]{32})/?\z",RegexOptions.CultureInvariant);
   if(!id.Success)throw new Exception("请粘贴扩展详情中的 32 位 ID，或完整的 chrome-extension:// 来源。");
   return id.Groups[1].Value;
  }
  void ExtensionSettings(Forward item,long gen){
   if(!ValidWebsite(item)||item.TCP)return;
   string address=item.WebURL+"v1";
   bool granted=!String.IsNullOrEmpty(item.ExtensionID);
   var box=new StackPanel();
   box.Children.Add(new TextBlock{Text="OpenAI 兼容地址（Base URL）",FontWeight=FontWeights.SemiBold,Margin=new Thickness(0,18,0,7)});
   box.Children.Add(new TextBox{Text=address,IsReadOnly=true,Style=(Style)main.FindResource(typeof(TextBox)),ToolTip=address});
   var actions=new WrapPanel{Margin=new Thickness(0,8,0,0)};
   var copy=PortAction("复制 /v1 地址",()=>Copy(address),true);
   actions.Children.Add(copy);
   actions.Children.Add(PortAction("复制完整对话地址",()=>Copy(address+"/chat/completions")));
   box.Children.Add(actions);
   box.Children.Add(new TextBlock{Text="在 edge://extensions 中查看扩展 ID。请只授权可信扩展，它可读取模型列表、发起对话并消耗服务资源。",TextWrapping=TextWrapping.Wrap,Foreground=Color("#4A6079"),LineHeight=21,Margin=new Thickness(0,12,0,0)});
   InputWindow("浏览器扩展 · 本机授权","「"+item.Name+"」仅允许一个扩展在这台电脑上访问模型列表和对话接口。"+(granted?"清空 ID 并保存即可撤销。":"默认关闭。"),
     "Edge / Chrome 扩展 ID",item.ExtensionID,granted?"保存":"确认授权",async(win,value)=>{
      var id=value==""&&granted?"":ExtensionId(value);
      Render(await Api(new{action="extension",Generation=gen,ID=item.ID,Target=id}));
      Label("Message").Text=id==""?"已撤销此服务的扩展授权。":"已允许该扩展访问此服务。请将 /v1 地址填入插件。";
     },box);
  }
  void SharePort(Forward item,long gen){
   var extra=new StackPanel();
   var ttl=new ComboBox{ItemsSource=new[]{"长期有效","1 小时","1 天","7 天","自定义小时数"},SelectedIndex=0,Height=35,Padding=new Thickness(8,5,8,5)};
   var hours=new TextBox{Text="24",MaxLength=4,Visibility=Visibility.Collapsed,Margin=new Thickness(0,7,0,0),Style=(Style)main.FindResource(typeof(TextBox))};
   ttl.SelectionChanged+=(s,e)=>hours.Visibility=ttl.SelectedIndex==4?Visibility.Visible:Visibility.Collapsed;
   extra.Children.Add(new TextBlock{Text="分享有效期",FontWeight=FontWeights.SemiBold,Margin=new Thickness(0,14,0,6)});
   extra.Children.Add(ttl);extra.Children.Add(hours);
   if(!state.Rules){ttl.IsEnabled=false;extra.Children.Add(new TextBlock{Text="限时分享需要飞牛端 0.3.0。",Style=(Style)main.FindResource("tip")});}
   InputWindow("分享连接","分享「"+item.Name+"」后，对方可使用整个端口，但无法修改、删除或再次分享这条规则。请对方先打开一次网关。","对方的飞牛登录名或 #UID","","确认分享",async (win,v)=>{
    if(v=="")throw new Exception("请填写接收账号。");
    int h;
    if(ttl.SelectedIndex==4){
     if(!int.TryParse(hours.Text,out h)||h<1||h>8760)throw new Exception("请填写 1 至 8760 之间的整小时数。");
    }else h=new[]{0,1,24,168}[ttl.SelectedIndex];
    var result=await Api(new{action="share",ID=item.ID,Target=v,TTL=h*3600,Generation=gen});
    portTab="Sent";Box("PortSearch").Clear();Render(result);
   },extra);
  }
  async void MapPort(Forward item,long gen){
   string suggestion=item.MappedPort>0?item.MappedPort.ToString():"";
   if(suggestion==""){
    try{var st=await Api(new{action="suggest-port",ID=item.ID,Generation=gen});if(st.Suggested>0)suggestion=st.Suggested.ToString();}
    catch(Exception ex){Label("Message").Text=ex.GetBaseException().Message;}
    if(gen!=state.Generation||!state.Online||quitting)return;
   }
   InputWindow("映射到这台电脑","为「"+item.Name+"」选择本机端口。新映射会推荐空闲端口，可自行修改，保存时重新检查。","访问电脑上的本机端口",suggestion,"保存映射",async (win,v)=>{
    int n;if(!int.TryParse(v,out n)||n<1||n>65535)throw new Exception("请输入 1 至 65535 之间的端口。");
    if(gen!=state.Generation||!state.Online)throw new Exception("当前连接已变化，请刷新后再试。");
    var previous=Array.Find(state.Forwards??new Forward[0],f=>f.ID!=item.ID&&f.MappedPort==n);
    string replaceID="";
    if(previous!=null){
     if(previous.Bound||previous.Online)throw new Exception("这个端口已分配给在线连接，请改用其他端口。");
     string warning="本机端口 "+n+" 为一条离线连接保留。要将它改为访问「"+item.Name+"」吗？\n\n原连接以后不会再自动使用此端口。只替换这台电脑上的映射。";
     if(MessageBox.Show(win,warning,"替换离线映射",MessageBoxButton.YesNo,MessageBoxImage.Warning,MessageBoxResult.No)!=MessageBoxResult.Yes)
      throw new Exception("已保留原映射。你也可以选择其他空闲端口。");
     replaceID=previous.ID;
    }
    var reply=await Api(new{action="map-port",ID=item.ID,Port=n,Generation=gen,ReplaceID=replaceID});
    portTab="Mapped";Box("PortSearch").Clear();Render(reply);
    Label("Message").Text="已在本机监听 127.0.0.1:"+n;
   });
  }
  Button PortAction(string name,Action run,bool blue=false){
   var btn=RowButton(name,run);
   if(blue){btn.Background=Color("#EBF2FF");btn.Foreground=Color("#1D55CA");btn.BorderBrush=Color("#DBE8FF");}
   return btn;
  }
  ContextMenu portMenu;
  string portStatusSnapshot;

  void ClosePortMenu(){
   if(portMenu!=null)portMenu.IsOpen=false;
  }
  void AddPortMenu(Panel ops,ContextMenu menu){
   var more=PortAction("···",()=>{
    ClosePortMenu();
    portMenu=menu;
    menu.IsOpen=true;
   });
   more.ToolTip="更多操作";
   menu.PlacementTarget=more;
   menu.Placement=PlacementMode.Custom;
   menu.CustomPopupPlacementCallback=(popup,target,offset)=>{
    double x=target.Width-popup.Width;
    return new[]{
     new CustomPopupPlacement(new Point(x,target.Height+3),PopupPrimaryAxis.Horizontal),
     new CustomPopupPlacement(new Point(x,-popup.Height-3),PopupPrimaryAxis.Horizontal)
    };
   };
   // WPF 菜单使用独立窗口。列表滚动或布局移动后不要把它留在旧位置。
   Point anchor=new Point();
   EventHandler moved=(s,e)=>{
    if(!more.IsVisible||!more.IsLoaded||more.TranslatePoint(new Point(),main)!=anchor)menu.IsOpen=false;
   };
   menu.Opened+=(s,e)=>{
    anchor=more.TranslatePoint(new Point(),main);
    more.LayoutUpdated+=moved;
   };
   menu.Closed+=(s,e)=>{
    more.LayoutUpdated-=moved;
    if(portMenu!=menu)return;
    portMenu=null;
    // 让当前菜单命令先执行，再应用打开期间收到的最新状态。
    main.Dispatcher.BeginInvoke(System.Windows.Threading.DispatcherPriority.Background,
     new Action(()=>{if(!quitting)RenderPorts(state);}));
   };
   ops.Children.Add(more);
  }
  static object PortRowKey(Forward v){
   // 只保留影响显示和命令的字段。详情窗口直接从 state 读取最新流量与检查时间。
   return new{v.ID,v.Name,v.Target,v.URL,v.WebURL,v.ExtensionID,v.NAS,v.TCP,v.Bound,v.MappedPort,v.SharedBy,
    v.Enabled,v.Local,v.Online,v.Device,Info=v.Info==null?null:new{v.Info.Pinned,v.Info.Limit,v.Info.Expires,Statistics=v.Info.Usage!=null}};
  }
  void Option(ContextMenu menu,string text,Action run){
   var entry=new MenuItem{Header=text,Padding=new Thickness(8,5,8,5)};
   entry.Click+=(s,e)=>run();menu.Items.Add(entry);
  }
  void Entry(Panel rows,string icon,string name,string detail,StackPanel ops,bool online,string status=""){
   var card=new DockPanel();
   DockPanel.SetDock(ops,Dock.Right);card.Children.Add(ops);
   var mark=new Border{CornerRadius=new CornerRadius(10),Background=Color(online?"#EEF4FF":"#EFF2F6"),Width=39,Height=39,VerticalAlignment=VerticalAlignment.Center,Margin=new Thickness(0,0,13,0),
    Child=new TextBlock{Text=icon,FontFamily=new FontFamily("Segoe MDL2 Assets"),FontSize=19,Foreground=Color(online?"#235AD6":"#75859A"),VerticalAlignment=VerticalAlignment.Center,HorizontalAlignment=HorizontalAlignment.Center}};
   DockPanel.SetDock(mark,Dock.Left);card.Children.Add(mark);
   var desc=new StackPanel{VerticalAlignment=VerticalAlignment.Center};
   var top=new DockPanel();
   if(status!=""){
    bool warning=status=="未响应"||status.StartsWith("HTTP 5");
    bool good=online&&(status.StartsWith("HTTP ")||status=="端口可达");
    var badge=new Border{CornerRadius=new CornerRadius(8),Margin=new Thickness(5,0,10,0),Padding=new Thickness(7,2,7,2),VerticalAlignment=VerticalAlignment.Center,
     Background=Color(warning?"#FFF0EB":good?"#E3F7F0":"#EEF2F7"),
     Child=new TextBlock{Text=status,FontSize=11,Foreground=Color(warning?"#A23B23":good?"#006B50":"#536983")}};
    DockPanel.SetDock(badge,Dock.Right);top.Children.Add(badge);
   }
   top.Children.Add(new TextBlock{Text=name,ToolTip=name,FontWeight=FontWeights.SemiBold,FontSize=15,TextTrimming=TextTrimming.CharacterEllipsis});
   desc.Children.Add(top);
   desc.Children.Add(new TextBlock{Text=detail,ToolTip=detail,FontSize=12,Margin=new Thickness(0,6,0,0),Foreground=Color("#586D88"),TextTrimming=TextTrimming.CharacterEllipsis});
   card.Children.Add(desc);
   rows.Children.Add(new Border{Style=(Style)main.FindResource("card"),Child=card,Padding=new Thickness(16,14,16,14),Margin=new Thickness(0,0,0,9)});
  }
  void RenderPorts(Reply s){
   var outgoing=s.Outgoing??new Permission[0];
   var rows=Find<StackPanel>("ForwardRows");
   var all=s.Forwards??new Forward[0];
   var mine=Array.FindAll(all,v=>String.IsNullOrEmpty(v.SharedBy)&&(v.Local||v.Online));
   var received=all.Where(v=>!String.IsNullOrEmpty(v.SharedBy)).Concat(s.Inactive??new Forward[0]).ToArray();
   var mapped=Array.FindAll(all,v=>v.MappedPort>0);
   PortPreview();
   B("AccountInfo").IsEnabled=B("CopyAccount").IsEnabled=s.Ready;
   var query=Box("PortSearch").Text.Trim();
   Visible("SearchHint",Box("PortSearch").Text=="");Visible("ClearSearch",Box("PortSearch").Text!="");
   B("ReloadLinks").IsEnabled=s.Online;
   Label("ForwardWarning").Text=s.Warning??"";
   Visible("ForwardWarning",!String.IsNullOrEmpty(s.Warning));
   Label("AccountLabel").Text=!s.Online?"登录飞牛后可转发端口":(s.Devices??new GatewayDevice[0]).Length+" 台电脑已连接    ·    收件号 #"+s.AccountID;
   var inactive=s.Inactive??new Forward[0];
   var key=json.Serialize(new{portTab,query,s.AccountID,s.Rules,s.Generation,s.Online,s.Ready,
    All=all.Select(PortRowKey),Inactive=inactive.Select(PortRowKey),outgoing});
   var status=json.Serialize(all.Concat(inactive).Select(v=>new{Badge=Reach(v),Active=v.Local&&v.TCP?v.Active:0}));
   // 状态变化可以等菜单收起。账号、权限或规则变化时必须先关闭菜单再移除锚点。
   if(key==forwardSnapshot&&(status==portStatusSnapshot||portMenu!=null&&portMenu.IsOpen))return;
   ClosePortMenu();
   forwardSnapshot=key;
   portStatusSnapshot=status;
   rows.Children.Clear();
   int i=0;
   var labels=new[]{"我的连接  "+mine.Length,"分享给我  "+received.Length,"我分享的  "+outgoing.Length,"本机映射  "+mapped.Length};
   foreach(var id in portTabs){
    B(id).Content=labels[i++];
    B(id).Background=Color(portTab==id?"#E1EBFF":"Transparent");
    B(id).Foreground=Color(portTab==id?"#1C54CA":"#516682");
   }
   long gen=s.Generation;
   if(portTab=="Sent"){
    foreach(var permission in outgoing){
     var record=permission;
     if(!Matches(query,record.Name,record.Recipient,"#"+record.User))continue;
     var actions=new StackPanel{Orientation=Orientation.Horizontal,VerticalAlignment=VerticalAlignment.Center};
     var revoke=PortAction("撤销分享",async()=>{
      if(MessageBox.Show(main,"停止向 "+record.Recipient+" 分享「"+record.Name+"」？正在使用的连接也会断开。","撤销分享",MessageBoxButton.YesNo,MessageBoxImage.Question)!=MessageBoxResult.Yes)return;
      await Guard(async()=>Render(await Api(new{action="revoke",ID=record.ID,Generation=gen})));
     });
     revoke.Foreground=Color("#AD2938");actions.Children.Add(revoke);
     Entry(rows,"\uE72D",record.Name,"分享给 "+record.Recipient+"   ·   #"+record.User+"   ·   "+Expiry(record.Expires),actions,true);
    }
   }else foreach(var row in (portTab=="Received"?received:portTab=="Mapped"?mapped:mine).OrderByDescending(Pinned)){
    var item=row;
    bool own=String.IsNullOrEmpty(item.SharedBy)&&portTab!="Mapped";
    if(!Matches(query,item.Name,item.Target,item.Device,item.SharedBy,item.MappedPort>0?item.MappedPort.ToString():"",item.TCP?"TCP":"HTTP"))continue;
    var ops=new StackPanel{Orientation=Orientation.Horizontal,VerticalAlignment=VerticalAlignment.Center};
    var menu=new ContextMenu();
    string source=item.Local?"本机  "+item.Target:item.NAS?"飞牛端口":String.IsNullOrEmpty(item.Device)?"其他电脑":item.Device;
    string text=(item.TCP?"TCP":"HTTP")+"  ·  "+source;
    if(!String.IsNullOrEmpty(item.SharedBy))text+="  ·  "+item.SharedBy+" 分享";
    if(item.TCP){
     if(item.Local){
      if(item.Active>0)text+="  ·  "+item.Active+" 个连接";
     }else{
      string endpoint="127.0.0.1:"+item.MappedPort;
      if(item.MappedPort>0){
       text="TCP  ·  "+endpoint+(item.Bound?"   ·   已映射":item.Online?"   ·   未监听":"   ·   已离线，保留端口");
       if(item.Bound)ops.Children.Add(PortAction("复制地址",()=>Copy(endpoint),true));
       Option(menu,"解除映射",async()=>await Guard(async()=>Render(await Api(new{action="map-port",ID=item.ID,Port=0,Generation=gen}))));
      }
      if(item.Online)ops.Children.Add(PortAction(item.MappedPort>0?"更改端口":"映射端口",()=>MapPort(item,gen),!item.Bound));
     }
    }else if(ValidWebsite(item)){
     if(item.Online)ops.Children.Add(PortAction("打开网页",()=>{
      try{Process.Start(new ProcessStartInfo(item.WebURL){UseShellExecute=true});}
      catch{Label("Message").Text="无法打开默认浏览器，请复制地址。";}
     },true));
     ops.Children.Add(PortAction("复制地址",()=>Copy(item.WebURL)));
     Option(menu,"复制程序调用地址",()=>Copy(item.URL));
     if(item.Online||!String.IsNullOrEmpty(item.ExtensionID)){
      if(!String.IsNullOrEmpty(item.ExtensionID))text+="  ·  已授权扩展";
      Option(menu,String.IsNullOrEmpty(item.ExtensionID)?"浏览器扩展授权…":"管理扩展授权…",()=>ExtensionSettings(item,gen));
     }
    }
    if(item.Online&&s.Rules){
     if(item.Info!=null&&item.Info.Expires>0)text+="  ·  "+Expiry(item.Info.Expires);
     if(item.Info!=null&&item.Info.Limit>0)text+="  ·  "+item.Info.Limit+" KiB/s";
     if(item.Info!=null&&item.Info.Usage!=null)Option(menu,"连接详情 · 改名与限速",()=>RuleDetails(item,gen));
     Option(menu,Pinned(item)?"取消置顶":"置顶到常用连接",async()=>await Guard(async()=>Render(await Api(new{action="settings",ID=item.ID,Pin=!Pinned(item),Generation=gen}))));
    }
    if(own&&item.Online)ops.Children.Add(PortAction("分享",()=>SharePort(item,gen)));
    if(item.Local){
     Option(menu,item.Enabled?"暂停转发":"恢复转发",async()=>await Guard(async()=>Render(await Api(new{action="forward-toggle",ID=item.ID,Enabled=!item.Enabled}))));
     Option(menu,"移除连接",async()=>{
      if(MessageBox.Show(main,"移除「"+item.Name+"」？原地址和 "+outgoing.Count(p=>p.Source==item.ID)+" 条分享将失效。","移除连接",MessageBoxButton.YesNo,MessageBoxImage.Question)!=MessageBoxResult.Yes)return;
      await Guard(async()=>Render(await Api(new{action="forward-delete",ID=item.ID})));
     });
    }
    if(menu.Items.Count>0)AddPortMenu(ops,menu);
    Entry(rows,item.TCP?"\uE968":item.NAS?"\uE950":"\uE774",(Pinned(item)?"★  ":"")+item.Name,text,ops,item.Online,Reach(item));
   }
   if(rows.Children.Count==0){
    string desc=query!=""?"没有匹配的连接，试试其他关键词。":!s.Online?"请先连接飞牛。":portTab=="Mapped"?"在远端 TCP 连接上点「映射端口」，即可从本机访问。":portTab=="Received"?"暂无收到的分享。对方可使用你的收件号分享。":portTab=="Sent"?"在「我的连接」里选择要分享的端口。":"还没有连接。在上方添加本机端口，或点「管理飞牛端口」。";
    rows.Children.Add(new Border{Style=(Style)main.FindResource("card"),Child=new TextBlock{Text=desc,Foreground=Color("#526887"),TextAlignment=TextAlignment.Center,TextWrapping=TextWrapping.Wrap,Margin=new Thickness(0,22,0,22)}});
   }
  }
 }
}
