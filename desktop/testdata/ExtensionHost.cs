using System;
using System.IO;
using System.Windows;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.Wpf;

// 只编入本机测试程序。扩展目录和空的浏览器目录都由测试用例临时创建。
class ExtensionHost {
 [STAThread] static int Main(string[] args) {
  var app=new Application();
  var view=new WebView2();
  var win=new Window{Content=view,Width=450,Height=270,ShowActivated=false,ShowInTaskbar=false,Opacity=0};
  win.Loaded+=async(s,e)=>{
   try{
    CoreWebView2Environment.SetLoaderDllFolderPath(AppDomain.CurrentDomain.BaseDirectory);
    var options=new CoreWebView2EnvironmentOptions("--disable-background-networking --disable-sync --no-first-run");
    options.AreBrowserExtensionsEnabled=true;
    var env=await CoreWebView2Environment.CreateAsync(null,args[1],options);
    await view.EnsureCoreWebView2Async(env);
    var ext=await view.CoreWebView2.Profile.AddBrowserExtensionAsync(args[0]);
    view.CoreWebView2.Navigate("chrome-extension://"+ext.Id+"/check.html");
    await System.Threading.Tasks.Task.Run(()=>Console.ReadLine());
    view.Dispose();
    app.Shutdown(0);
   }catch(Exception err){Console.Error.WriteLine(err.Message);app.Shutdown(2);}
  };
  return app.Run(win);
 }
}
