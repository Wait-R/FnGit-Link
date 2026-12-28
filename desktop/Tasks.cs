using System;
using System.IO;
using System.Diagnostics;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using Forms = System.Windows.Forms;

namespace FnGit {
 public class DownloadRow {
  public string ID {get;set;}
  public string File,Name,Tag,Path,State,Problem;
  public long Done,Size,Seconds,Speed;
  public double Percent {get{return Size==0?(State=="已完成"?100:0):100.0*Done/Size;}}
  public string Display {get{return String.Format("{0}    {1:0.#}%    {2}    ·    {3} / {4}",State,Percent,File,Name,Tag);}}
 }
 internal partial class Desktop {
  string TaskFolder(){
   using(var picker=new Forms.FolderBrowserDialog{Description="保存到新文件，遇到同名文件将停止"}){
    return picker.ShowDialog()==Forms.DialogResult.OK?picker.SelectedPath:null;
   }
  }
  ListBox TaskList {get{return Find<ListBox>("Tasks");}}
  DownloadRow SelectedTask {get{return TaskList.SelectedItem as DownloadRow;}}
  void TaskDetails(){
   var row=SelectedTask;
   bool running=row!=null&&(row.State=="下载中"||row.State=="等待中");
   B("PauseTask").IsEnabled=running;
   B("CancelTask").IsEnabled=row!=null&&row.State!="已完成"&&row.State!="已取消";
   B("ShowTask").IsEnabled=row!=null;
   B("RemoveTask").IsEnabled=B("RetryTask").IsEnabled=row!=null&&!running;
   B("ResumeTask").IsEnabled=row!=null&&!running&&row.State!="已完成";
   Find<ProgressBar>("Progress").Value=row==null?0:row.Percent;
   Label("TaskInfo").Text=row==null?"选择任务可查看进度和保存位置。":
    String.Format("{0:0.00} / {1:0.00} MiB    {2}\n{3}",row.Done/1048576.0,row.Size/1048576.0,
    row.Speed>0?String.Format("{0:0.00} MiB/s    预计剩余 {1} 秒",row.Speed/1048576.0,row.Seconds):row.Problem,row.Path);
  }
  int lastLimit;
  bool lastAuto;
  void ShowTasks(Reply data){
   var rows=data.Tasks??new DownloadRow[0];
   var id=TaskList.SelectedValue;
   int complete=0,active=0;
   foreach(var row in rows){if(row.State=="已完成")complete++;if(row.State=="下载中")active++;}
   Label("TaskCount").Text=String.Format("{0} 下载中    {1} / {2} 完成",active,complete,rows.Length);
   Label("TaskHint").Text=data.Limit>0?"从 Git 仓库的 Release 附件加入任务。保存前校验 SHA-256。":"请先连接原设备与账号，再查看下载记录。";
   Label("CacheInfo").Text=String.Format("本端口所有账号缓存    {0:0.00} MiB",data.Cache/1048576.0);
   TaskList.ItemsSource=rows;
   if(id!=null)TaskList.SelectedValue=id;
   if(TaskList.SelectedIndex<0&&rows.Length!=0)TaskList.SelectedIndex=0;
   TaskDetails();
   B("ApplyTasks").IsEnabled=data.Limit>0;
   if(lastLimit!=data.Limit||lastAuto!=data.Auto){
    Find<ComboBox>("TaskLimit").SelectedIndex=Math.Max(0,data.Limit-1);
    Find<CheckBox>("TaskAuto").IsChecked=data.Auto;
    lastLimit=data.Limit;lastAuto=data.Auto;
   }
  }
  async Task ReadTasks(){ShowTasks(await Api(new{action="task-list"}));}
  async Task ChangeTask(string command,bool choose){
   var row=SelectedTask;
   if(row==null)return;
   string folder=choose?TaskFolder():"";
   if(folder!=null)ShowTasks(await Api(new{action=command,ID=row.ID,Folder=folder}));
  }
  void WireTasks(){
   TaskList.SelectionChanged+=(s,e)=>TaskDetails();
   On("TasksNav",async()=>{Select("Tasks");await ReadTasks();});
   On("PauseTask",()=>ChangeTask("task-pause",false));
   On("CancelTask",()=>ChangeTask("task-cancel",false));
   On("RemoveTask",()=>ChangeTask("task-remove",false));
   On("RetryTask",()=>ChangeTask("task-resume",true));
   On("ResumeTask",()=>ChangeTask("task-resume",false));
   On("ShowTask",()=>{
    if(SelectedTask!=null)Process.Start(new ProcessStartInfo(Path.GetDirectoryName(SelectedTask.Path)){UseShellExecute=true});
    return Task.FromResult(0);
   });
   On("ApplyTasks",async()=>{
    ShowTasks(await Api(new{action="task-settings",Limit=Find<ComboBox>("TaskLimit").SelectedIndex+1,Auto=Find<CheckBox>("TaskAuto").IsChecked==true}));
    Label("Message").Text="设置已保存。降低并发数会等待当前任务完成。";
   });
   On("CleanTasks",async()=>{
    if(MessageBox.Show(main,"清理此端口下所有账号的空闲分片？暂停的任务可能需要从头下载。已保存文件不受影响。","清理下载缓存",MessageBoxButton.YesNo,MessageBoxImage.Question,MessageBoxResult.No)==MessageBoxResult.Yes)
     ShowTasks(await Api(new{action="task-clean"}));
   });
  }
 }
}
