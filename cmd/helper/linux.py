"""FnGit Link Linux desktop. Communicates only with its own Go process."""
import http.client
import json
import queue
import os
import re
from pathlib import Path
import sys
import threading
import tkinter as tk
from tkinter import ttk, messagebox, filedialog
import webbrowser

address = sys.argv[1]
token = sys.stdin.readline().strip()
local = "http://" + address
root = tk.Tk()
root.title("Fn统一网关   ·   0.4.4-3")
root.minsize(740, 565)
root.geometry("834x635")
style = ttk.Style()
style.theme_use("clam")
style.configure(".", font=("sans", 11), background="#f5f8ff", foreground="#1b2b3c")
style.configure("TButton", padding=(12, 8), background="white", bordercolor="#cbd8df")
style.configure("TNotebook.Tab", padding=(12, 11))
style.map("TNotebook.Tab", background=[("selected", "#dce9ff")])
style.configure("Accent.TButton", background="#2865f6", foreground="white")
style.map("Accent.TButton", background=[("active", "#1948bd")])
style.configure("TEntry", padding=8)
style.configure("Title.TLabel", font=("sans", 16, "bold"))
head = tk.Frame(root, bg="#FFFFFF", padx=24, pady=17)
head.pack(fill="x")
tk.Label(head, text="Fn统一网关", bg="#FFFFFF", fg="#182d57", font=("sans", 18, "bold")).pack(side="left")
status = tk.StringVar(value="未连接")
tk.Label(head, textvariable=status, bg="#FFFFFF", fg="#265dde", font=("sans", 11)).pack(side="right")
tabs = ttk.Notebook(root)
tabs.pack(padx=22, pady=16, fill="both", expand=True)
def panel(title):
    box = ttk.Frame(tabs, padding=22)
    tabs.add(box, text=title)
    return box

device, git, downloads, relay, diagnostics, settings = [panel(n) for n in ("设备连接", "Git 仓库", "下载任务", "HTTP 转发", "连接诊断", "偏好设置")]
message = tk.StringVar(value="本机服务  ·  " + address)
ttk.Label(root, textvariable=message, wraplength=680).pack(anchor="w", padx=25, pady=(0, 15))
jobs, results = queue.Queue(), queue.Queue()
# 主线程记录从入队到收到结果的请求数，包含工作线程已取出但尚未完成的请求。
pending = 0
current, names = {}, {}
def worker():
    while True:
        action, args = jobs.get()
        conn = http.client.HTTPConnection(address, timeout=21)
        try:
            conn.request("POST", "/api", json.dumps(dict(action=action, **args)), {
                "Content-Type": "application/json", "Origin": local,
                "X-FnGit-UI": "1", "X-FnGit-Desktop": token})
            res = conn.getresponse()
            body = res.read().decode()
            if res.status != 200:
                raise ValueError(body.strip())
            result = json.loads(body)
            if action=="forward-probe":
                result["ID"]=args["id"]
            results.put((action, result, ""))
        except Exception as error:
            results.put((action, {"ID":args.get("id")}, str(error)))
        finally:
            conn.close()
threading.Thread(target=worker, daemon=True).start()

def act(action, **args):
    if not pending:
        task_action(action, **args)

def copy(value):
    if value:
        root.clipboard_clear()
        root.clipboard_append(value)
        message.set("已复制到剪贴板")

def line(parent):
    f = ttk.Frame(parent)
    f.pack(fill="x", pady=8)
    return f

def button(parent, label, action, accent=False):
    b = ttk.Button(parent, text=label, command=action, style="Accent.TButton" if accent else "TButton")
    b.pack(side="left", padx=(0, 9))
    return b

def field(parent, title, init=""):
    ttk.Label(parent, text=title).pack(anchor="w", pady=(5, 3))
    f = ttk.Entry(parent)
    f.pack(fill="x", pady=3)
    f.insert(0, init)
    return f

def explain(parent, text):
    ttk.Label(parent, text=text, wraplength=610, foreground="#516778").pack(anchor="w", pady=10)

ttk.Label(device, text="连接飞牛 NAS", style="Title.TLabel").pack(anchor="w")
explain(device, "输入 FN Connect 入口或设备地址。首次使用短网址时，在官方浏览器页面登录并打开 FnGit Link，点击顶部电脑图标，选择「Linux 首次使用 FN Connect」。")
prefs = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home()/".config")/"FnGitLink"/("device-"+address.split(":")[-1]+".json")
try:
    saved = json.loads(prefs.read_text(encoding="utf-8"))
    if not isinstance(saved, dict):
        saved = {}
except (OSError, ValueError):
    saved = {}
host = field(device, "FN Connect 或局域网地址", saved.get("entry", ""))
entry = ""
waiting = False
def remember(value, origin, reconnect):
    global saved
    saved = dict(entry=value, origin=origin, auto=reconnect)
    try:
        prefs.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        temp = prefs.with_suffix(".tmp")
        temp.write_text(json.dumps(saved), encoding="utf-8")
        temp.chmod(0o600)
        temp.replace(prefs)
    except OSError:
        message.set("无法保存地址，下次需要重新输入。")
def login(automatic=False):
    global entry, waiting
    if pending or current.get("Online"):
        return
    entry = host.get().strip()
    short = re.fullmatch(r"https://fnos\.net/[\w-]{1,100}/?", entry, re.ASCII | re.I)
    waiting = False
    if short and automatic and saved.get("origin", "").startswith("https://"):
        act("connect", url=saved["origin"])
    elif short:
        waiting = True
        act("wait-device")
    else:
        act("connect", url=entry)
def disconnect():
    global waiting
    if pending:
        return
    waiting = False
    remember(entry, current.get("Origin",""), False)
    act("disconnect")
actions = line(device)
button(actions, "登录并连接", login, True)
button(actions, "断开", disconnect)
explain(device, "登录状态由系统浏览器保管，请保留连接页。首次授权后自动保存设备地址，重启时恢复连接。点击断开可停止自动连接。仅在可信局域网使用 HTTP。")

# XDG autostart entries are per user and per port. Never write browser data.
app_file = sys.argv[2] if len(sys.argv) > 2 else ""
minimized = len(sys.argv) > 3 and sys.argv[3] == "true"
port = str(int(address.rsplit(":",1)[1]))
config_home = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home()/".config")
start_file = config_home/"autostart"/("fngit-link-"+port+".desktop")
startup = tk.BooleanVar()
startup_mode = tk.StringVar(value="显示主界面")
startup_hint = tk.StringVar()
def xdg_entry(quiet):
    if not os.path.isabs(app_file) or any(ord(c)<32 for c in app_file):
        raise ValueError("无法确定程序路径")
    # Desktop Entry escapes are processed before Exec quoting and field codes.
    path = "".join(("\\"+c if c in ('"',chr(36),chr(96),'\\') else c) for c in app_file)
    path = path.replace("\\","\\\\").replace("%","%%")
    cmd = '"'+path+'" -port '+port+(' -silent' if quiet else '')
    return "[Desktop Entry]\nType=Application\nName=Fn统一网关\nExec="+cmd+"\nTerminal=false\n"
def read_launch():
    try:
        text = start_file.read_text(encoding="utf-8") if start_file.is_file() else ""
        startup.set(bool(text))
        quiet = " -silent\n" in text
        startup_mode.set("静默启动（最小化）" if quiet else "显示主界面")
        modes.configure(state="readonly" if text else "disabled")
        hint = "自启动已关闭。手动打开程序时显示主界面。"
        if text:
            hint = "登录后生效。系统浏览器仍可能打开授权页，请保留该页面。" if text==xdg_entry(quiet) else "自启动位置已变化，请关闭再开启以使用此版本。"
        startup_hint.set(hint)
    except (OSError,ValueError) as e:
        startup_hint.set("读取自启动项失败  "+str(e))
def save_launch(*_):
    import tempfile
    try:
        if startup.get():
            value = xdg_entry(startup_mode.get().startswith("静默"))
            start_file.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            with tempfile.NamedTemporaryFile(dir=start_file.parent, mode="w", encoding="utf-8", delete=False) as temp:
                temp.write(value)
            try:
                os.replace(temp.name,start_file)
            finally:
                Path(temp.name).unlink(missing_ok=True)
        else:
            start_file.unlink(missing_ok=True)
        read_launch()
    except (OSError,ValueError) as e:
        read_launch()
        startup_hint.set("未能修改开机启动项  "+str(e))
ttk.Label(settings, text="启动与后台运行", style="Title.TLabel").pack(anchor="w")
explain(settings, "仅对当前用户和端口生效。需要支持 XDG 自启动的 Linux 桌面。")
ttk.Checkbutton(settings,text="开机自启动",variable=startup,command=save_launch).pack(anchor="w",pady=12)
modes = ttk.Combobox(settings,textvariable=startup_mode,values=("显示主界面","静默启动（最小化）"),width=26)
modes.pack(anchor="w",pady=8)
modes.bind("<<ComboboxSelected>>",save_launch)
ttk.Label(settings,textvariable=startup_hint,wraplength=590).pack(anchor="w",pady=12)
rate=tk.StringVar(value="0")
rate_hint=tk.StringVar()
def save_rate():
    if not rate.get().isascii() or not rate.get().isdigit() or len(rate.get())>7:
        message.set("请输入 0 或 16 至 1048576 之间的整数")
        return
    task_action("bandwidth", Rate=int(rate.get()))
ttk.Label(settings,text="大文件下载限速",style="Title.TLabel").pack(anchor="w")
limits=line(settings)
ttk.Entry(limits,textvariable=rate,width=9).pack(side="left")
ttk.Label(limits,text="KiB/s").pack(side="left",padx=8)
button(limits,"2 Mbps 上行",lambda:rate.set("160"))
button(limits,"不限速",lambda:rate.set("0"))
button(limits,"应用",save_rate,True)
ttk.Label(settings,textvariable=rate_hint).pack(anchor="w")
explain(settings, "程序路径  "+app_file)
read_launch()
formats = {}
format_label = tk.StringVar()
def repo_remote(suffix):
    source = entry.rstrip("/") if re.fullmatch(r"https://fnos\.net/[\w-]{1,100}/?", entry, re.ASCII|re.I) else current["Origin"]
    return source + "/app/fngitlink" + suffix
def show_command(*_):
    name = projects.get()
    format_label.set(formats.get(name,""))
    if not current.get("Online") or name not in names:
        command.set("")
        return
    suffix = names[name]
    remote = repo_remote(suffix)
    command.set('git clone -c "url.' + local + suffix + '.insteadOf=' + remote + '" "' + remote + '"')

def open_git(selected=False):
    if current.get("Online"):
        webbrowser.open(current["Origin"] + "/app/fngitlink/" + ("#name="+projects.get().split("/")[-1]+("&owner="+projects.get().split("/")[0] if "/" in projects.get() else "") if selected and projects.get() in names else ""))
    else:
        message.set("请先连接飞牛")

actions = line(git)
button(actions, "仓库管理", open_git, True)
button(actions, "刷新列表", lambda:act("catalog"))
button(actions, "打开仓库", lambda:open_git(True))
ttk.Label(actions, textvariable=format_label).pack(side="left", padx=8)
descriptions = {}
search = field(git, "搜索仓库名或描述")
def filter_projects(*_):
    term = search.get().strip().casefold()
    choices = [n for n in names if term in (n+" "+descriptions.get(n, "")).casefold()]
    projects["values"] = choices
    projects.set(projects.get() if projects.get() in choices else next(iter(choices), ""))
    show_command()
search.bind("<KeyRelease>",filter_projects)
search.bind("<Escape>",lambda e:search.delete(0,"end"))
projects = ttk.Combobox(git, state="readonly")
projects.pack(fill="x", pady=10)
projects.bind("<<ComboboxSelected>>",show_command)
command = tk.StringVar()
ttk.Label(git, textvariable=command, font=("monospace", 10), wraplength=616).pack(anchor="w", pady=8)
actions = line(git)
button(actions, "复制克隆命令", lambda:copy(command.get()), True)
button(actions, "复制地址", lambda:copy(repo_remote(names[projects.get()])) if projects.get() in names and current.get("Online") else None)
def asset_request(params,receiver):
    conn=http.client.HTTPConnection(address,timeout=90)
    try:
        conn.request("POST","/api",json.dumps(params),{"Content-Type":"application/json",
            "Origin":local,"X-FnGit-UI":"1","X-FnGit-Desktop":token})
        response=conn.getresponse()
        if response.status>=500:
            raise ConnectionError(response.read(4096).decode().strip())
        if response.status!=200:
            raise ValueError(response.read(4096).decode().strip())
        return receiver(response)
    finally:
        conn.close()

def save_release(params,entry,dest,stop,report):
    import tempfile, hashlib
    dest=Path(dest)
    size=entry["Size"]
    if not 0<=size<=2**31 or not re.fullmatch("[0-9a-f]{64}",entry["SHA256"]):
        raise ValueError("附件信息无效")
    if dest.exists():
        raise FileExistsError("同名文件已存在，请更换文件名")
    def receive(res):
        if int(res.getheader("Content-Length","-1"))!=size:
            raise ValueError("附件长度与发布记录不一致")
        total=last=0
        digest=hashlib.sha256()
        tmp=tempfile.NamedTemporaryFile(prefix=".fngit-",suffix=".part",dir=dest.parent,delete=False)
        try:
            with tmp:
                while not stop.is_set():
                    data=res.read(131072)
                    if not data:
                        break
                    total+=len(data)
                    if total>size:
                        raise ValueError("附件超过预期长度")
                    digest.update(data)
                    tmp.write(data)
                    if total-last>=1048576:
                        report(total)
                        last=total
            if stop.is_set():
                raise ValueError("已停止下载，可重选同一附件继续")
            if total!=size:
                raise ConnectionError("附件传输中断，可重新下载以继续")
            if digest.hexdigest()!=entry["SHA256"]:
                raise ValueError("SHA-256 不一致，已中止保存")
            os.link(tmp.name,dest)
        finally:
            Path(tmp.name).unlink(missing_ok=True)
    asset_request(dict(params,action="release-file",File=entry["Name"],Digest=entry["SHA256"]),receive)

def retry_download(attempt,stop,notify):
    for retry in range(3):
        try:
            return attempt()
        except (ConnectionError,TimeoutError,http.client.IncompleteRead) as exc:
            if retry==2 or stop.is_set():
                raise
            notify(retry+1)
            if stop.wait(retry+1):
                raise ValueError("已中断，可稍后续传") from exc

def pick_release():
    from tkinter import filedialog
    selected=projects.get()
    if not current.get("Online") or selected not in names:
        message.set("请连接飞牛并选择一个仓库")
        return
    _,_,owner,repo=names[selected].split("/")
    params=dict(Origin=current["Origin"],Owner=owner,Name=repo[:-4])
    win=tk.Toplevel(root)
    win.title("Release 附件 · "+selected)
    win.transient(root)
    win.grab_set()
    box=ttk.Frame(win,padding=20)
    box.pack(fill="both",expand=True)
    rows=[]
    events=queue.Queue()
    stop=threading.Event()
    loading=True
    def field(text):
        ttk.Label(box,text=text).pack(anchor="w",pady=5)
        item=ttk.Combobox(box,width=54,state="readonly")
        item.pack(fill="x",pady=(0,6))
        return item
    tags=field("发布标签")
    files=ttk.Treeview(box,columns=("name","size","status"),show="headings",height=5,selectmode="extended")
    for k,title,width in [("name","下载任务",285),("size","大小",105),("status","进度",135)]:
        files.heading(k,text=title)
        files.column(k,width=width,stretch=k=="name")
    files.pack(fill="x",pady=(2,8))
    def selected_index():
        return int(files.selection()[0]) if files.selection() else 0
    info=tk.StringVar()
    feedback=tk.StringVar(value="正在读取发布记录…")
    ttk.Label(box,textvariable=info,wraplength=510).pack(anchor="w",pady=6)
    progress=ttk.Progressbar(box,maximum=100)
    progress.pack(fill="x",pady=6)
    ttk.Label(box,textvariable=feedback,wraplength=510).pack(anchor="w",pady=6)
    def describe(*_):
        data=rows[tags.current()]["Files"][selected_index()]
        info.set(f'{data["Size"]:,} 字节\nSHA-256  {data["SHA256"]}')
        if loading:
            return
        saved=data.get("Saved",0)
        feedback.set("已找到本地缓存，重选下载位置即可继续。" if saved else "请核对大小与摘要，已有文件不会被覆盖。")
        download.configure(text="继续下载" if saved else "下载并校验")
        progress["value"]=100*saved/max(1,data["Size"])
    def choose(*_):
        for child in files.get_children():
            files.delete(child)
        for i,f in enumerate(rows[tags.current()]["Files"]):
            offset=f.get("Saved",0)
            text=f.get("Status") or ("可续传 %.0f%%"%(offset*100/max(1,f["Size"])) if offset else "待下载")
            files.insert("","end",iid=str(i),values=(f["Name"],"%.2f MiB"%(f["Size"]/1048576),text))
        files.selection_set("0")
        describe()
    tags.bind("<<ComboboxSelected>>",choose)
    files.bind("<<TreeviewSelect>>",describe)
    def get_index():
        try:
            data=asset_request(dict(params,action="release-files"),lambda r:json.loads(r.read(32<<20)))
            params["Session"]=data.get("Session","")
            events.put(("list",data["Releases"]))
        except Exception as ex:
            events.put(("error",str(ex)))
    def enqueue():
        if loading or not files.selection():
            return
        group=rows[tags.current()]
        items=[group["Files"][int(i)] for i in files.selection()]
        folder=filedialog.askdirectory(parent=win,mustexist=True,title="选择保存目录，已有文件不会被覆盖")
        if folder:
            task_action("task-add",**params,Tag=group["Tag"],Folder=folder,
                        Items=[dict(File=f["Name"],Size=f["Size"],Digest=f["SHA256"]) for f in items])
            win.destroy()
            tabs.select(downloads)
    def start():
        nonlocal loading
        if len(files.selection())!=1:
            feedback.set("多选附件请使用「加入下载队列」。")
            return
        row=rows[tags.current()]
        item=row["Files"][selected_index()]
        if "/" in item["Name"] or item["Name"] in (".",".."):
            feedback.set("附件名称无效")
            return
        dest=filedialog.asksaveasfilename(parent=win,initialfile=item["Name"],title="请选择新的文件名")
        if not dest:
            return
        stop.clear()
        loading=True
        active=files.selection()[0] if files.selection() else "0"
        files.set(active,"status","正在下载")
        files.bind("<Button-1>",lambda e:"break")
        files.bind("<Key>",lambda e:"break")
        for w in (tags,download):
            w.configure(state="disabled")
        cancel.configure(text="取消下载")
        feedback.set("正在下载…")
        progress["value"]=0
        def work():
            try:
                import time
                def attempt():
                    begin = time.monotonic()
                    def progress_report(n):
                        rate=n/max(0.1,time.monotonic()-begin)
                        events.put(("progress",(100*n/max(1,item["Size"]),rate/1048576,(item["Size"]-n)/max(1,rate))))
                    save_release(dict(params,Tag=row["Tag"]),item,dest,stop,progress_report)
                retry_download(attempt,stop,lambda n: events.put(("retry",n)))
                events.put(("saved","SHA-256 校验通过，已保存到 "+dest))
            except Exception as ex:
                events.put(("error",str(ex)))
        threading.Thread(target=work,daemon=True).start()
    def close():
        if loading and rows:
            stop.set()
            feedback.set("正在取消…")
        else:
            win.destroy()
    actions=line(box)
    button(actions,"加入下载队列",enqueue)
    download=button(actions,"下载并校验",start,True)
    download.configure(state="disabled")
    cancel=button(actions,"关闭",close)
    win.protocol("WM_DELETE_WINDOW",close)
    def drain():
        nonlocal loading
        while not events.empty():
            action,value=events.get()
            if action=="retry":
                feedback.set("连接中断，正在重试 %d / 2"%value)
                continue
            if action=="progress":
                progress["value"]=value[0]
                feedback.set("已处理 %.1f%%    %.1f MiB/s    预计剩余 %.0f 秒"%value)
                continue
            loading=False
            if action=="list":
                rows.extend(value)
                if rows:
                    tags["values"]=[v["Tag"] for v in rows]
                    tags.current(0)
                    choose()
                else:
                    feedback.set("这个仓库还没有已发布的附件。")
            else:
                feedback.set(value)
                progress["value"]=100 if action=="saved" else 0
            if rows:
                tags.configure(state="readonly")
                files.unbind("<Button-1>")
                files.unbind("<Key>")
                if action in ("saved","error"):
                    active=files.selection()[0] if files.selection() else "0"
                    rec=rows[tags.current()]["Files"][int(active)]
                    rec["Status"]="已校验" if action=="saved" else "已中断" if stop.is_set() else "下载失败"
                    if action=="saved":
                        rec["Saved"]=0
                    files.set(active,"status",rec["Status"])
                    download.configure(text="下载并校验" if action=="saved" else "重新下载")
                download.configure(state="normal")
                cancel.configure(text="关闭")
        win.after(100,drain)
    win.after(100,drain)
    threading.Thread(target=get_index,daemon=True).start()

button(actions,"Release 附件",pick_release)

# 任务由本机引擎调度。即使正在刷新状态也要接收用户的操作。
def task_action(action, **args):
    global pending
    pending += 1
    jobs.put((action,args))

task_hint=tk.StringVar(value="在 Git 仓库中打开 Release 附件，按 Ctrl 或 Shift 多选后加入队列。")
ttk.Label(downloads,textvariable=task_hint).pack(anchor="w",pady=(0,8))
table=ttk.Treeview(downloads,columns=("file","state","done","speed","eta"),show="headings",height=6,selectmode="browse")
for col,title,width in [("file","附件",210),("state","状态",80),("done","进度",75),("speed","平均速度",110),("eta","预计剩余",90)]:
    table.heading(col,text=title)
    table.column(col,width=width,stretch=col=="file")
table.pack(fill="both",expand=True)
task_data={}
detail=tk.StringVar()
ttk.Label(downloads,textvariable=detail,wraplength=630).pack(anchor="w",pady=6)

def current_task():
    return task_data.get(table.focus())

def task_detail(*_):
    row=current_task()
    detail.set(("%s / %s  ·  %.2f / %.2f MiB  %s\n%s"%(row["Name"],row["Tag"],row["Done"]/1048576,row["Size"]/1048576,row["Problem"],row["Path"])) if row else "选择任务查看进度与保存位置。")

def change_task(action):
    row=current_task()
    if not row:
        message.set("请先选择任务")
        return
    if action=="folder":
        webbrowser.open(Path(row["Path"]).parent.as_uri())
        return
    folder=""
    if action=="retry":
        folder=filedialog.askdirectory(mustexist=True,title="重新下载到其他目录")
        if not folder:
            return
        action="resume"
    task_action("task-"+action,ID=row["ID"],Folder=folder)

def clean_tasks():
    if messagebox.askyesno("清理缓存","清理本端口所有账号的空闲分片？暂停的任务可能需要重新下载，已保存文件不受影响。",default="no"):
        task_action("task-clean")

table.bind("<<TreeviewSelect>>",task_detail)
task_buttons=line(downloads)
for label,op in [("继续","resume"),("暂停","pause"),("取消","cancel"),("另存重下","retry"),("打开目录","folder"),("移除记录","remove")]:
    button(task_buttons,label,lambda op=op:change_task(op),op=="resume")
options=line(downloads)
ttk.Label(options,text="同时下载").pack(side="left")
limit=ttk.Combobox(options,width=3,state="readonly",values=(1,2,3,4))
limit.set("2")
limit.pack(side="left",padx=10)
auto=tk.BooleanVar()
ttk.Checkbutton(options,text="重连后自动恢复未完成任务",variable=auto).pack(side="left",padx=10)
button(options,"应用",lambda:task_action("task-settings",Limit=int(limit.get()),Auto=auto.get()))
cache_line=line(downloads)
cache=tk.StringVar()
ttk.Label(cache_line,textvariable=cache).pack(side="left",padx=(0,16))
button(cache_line,"清理空闲缓存",clean_tasks)
last_options=None

def show_tasks(data):
    global last_options
    rows=data.get("Tasks") or []
    task_hint.set("下载任务中心  ·  共 %d 项，保存前校验 SHA-256"%len(rows) if data["Limit"] else "请先连接原设备与账号，再查看下载记录。")
    cache.set("本端口所有账号缓存  %.2f MiB"%(data["Cache"]/1048576))
    prefs=data["Limit"],data["Auto"]
    if last_options!=prefs:
        last_options=prefs
        limit.set(str(data["Limit"] or 2))
        auto.set(data["Auto"])
    task_data.clear()
    for row in rows:
        k=row["ID"]
        task_data[k]=row
        if not table.exists(k):
            table.insert("","end",iid=k)
        pct=100 if row["State"]=="已完成" else 100*row["Done"]/max(1,row["Size"])
        table.item(k,values=(row["File"],row["State"],"%.1f%%"%pct,"%.2f MiB/s"%(row["Speed"]/1048576) if row["Speed"] else "—","%d 秒"%row["Seconds"] if row["Speed"] else "—"))
    for k in table.get_children():
        if k not in task_data:
            table.delete(k)
    task_detail()

report=tk.StringVar()
def diagnose(choose=False):
    folder=filedialog.askdirectory(mustexist=True,title="选择本机 Git 仓库根目录") if choose else ""
    if choose and not folder:
        return
    report.set("正在检查本机环境和飞牛通道…")
    copy_report.configure(state="disabled")
    task_action("diagnose",Folder=folder)

explain(diagnostics,"检查本机 Git、Git LFS 和当前飞牛通道。选择本机仓库可检查 origin 的地址映射，不会拉取或推送代码。")
checks=line(diagnostics)
button(checks,"重新检查",diagnose,True)
button(checks,"选择仓库并检查…",lambda:diagnose(True))
copy_report=button(checks,"复制脱敏报告",lambda:copy(report.get()))
ttk.Label(diagnostics,textvariable=report,background="white",padding=12,wraplength=620).pack(fill="x",pady=8)
explain(diagnostics,"速度为检查期间的采样值。报告不含地址、账号、路径、仓库名和凭据。")
def tab_changed(*_):
    if tabs.select()==str(downloads):
        task_action("task-list")
    elif tabs.select()==str(diagnostics):
        diagnose()
tabs.bind("<<NotebookTabChanged>>",tab_changed)
explain(git, "将命令粘贴到项目父目录的终端中执行。首次克隆后，可以在 VS Code 中打开项目目录。")

ttk.Label(relay,text="本机 HTTP 地址或端口                              服务名称（可选）").pack(anchor="w")
actions = line(relay)
target = ttk.Entry(actions, width=24)
target.insert(0, "127.0.0.1:1234")
target.pack(side="left", padx=(0,8))
label = ttk.Entry(actions, width=16)
label.pack(side="left", padx=(0,8), fill="x", expand=True)
def add_link(*_):
    act("forward-add", name=label.get(), target=target.get())
button(actions, "生成固定链接", add_link, True)
target.bind("<Return>", add_link)
label.bind("<Return>", add_link)
button(actions, "刷新", lambda:act("forward-list"))
rows = ttk.Treeview(relay, columns=("name","source","state","requests"), show="headings", height=4, selectmode="browse")
for k, name, width in [("name","服务名称",200),("source","来源",180),("state","状态",100),("requests","累计 / 活动",106)]:
    rows.heading(k, text=name)
    rows.column(k, minwidth=68, width=width)
scroll = ttk.Scrollbar(relay, orient="vertical", command=rows.yview)
rows.configure(yscrollcommand=scroll.set)
rows.pack(fill="both",expand=True)
scroll.place(in_=rows,relx=1,rely=0,relheight=1,anchor="ne")
items = {}
url = tk.StringVar()
ttk.Entry(relay, textvariable=url, state="readonly", font=("monospace",10)).pack(fill="x",pady=(9,0))
def selected():
    return items.get(rows.focus(), {})
def select(*_):
    row = selected()
    url.set(row.get("URL",""))
    toggle.configure(text="暂停" if row.get("Enabled") else "启用", state="normal" if row.get("Local") else "disabled")
    remove.configure(state="normal" if row.get("Local") else "disabled")
    for check in (check_http,check_models):
        check.configure(state="normal" if row.get("Online") else "disabled")
    watch.configure(text="关闭监测" if row.get("Watching") else "开启监测",state="normal" if row.get("Online") or row.get("Watching") else "disabled")
    monitor_text.set(row.get("Health") or "等待服务上线" if row.get("Watching") else "监测默认关闭，开启后在本页每分钟检查一次")
    if not row.get("Online") or row.get("ID")!=probe_id:
        probe_report.set("")
scope=tk.StringVar(value="全部链接")
def update_links(links):
    choice=scope.get()
    if choice!="全部链接":
        links=[f for f in links if (f["Local"] if choice=="本机提供" else not f["Local"] if choice=="其他电脑" else f["Local"] and not f["Enabled"])]
    if list(items.values()) == links:
        return
    chosen = rows.focus()
    items.clear()
    rows.delete(*rows.get_children())
    for f in links:
        items[f["ID"]] = f
        rows.insert("", "end", iid=f["ID"], values=(f["Name"], f["Target"] or f.get("Device") or "另一台电脑",
            "已发布" if f["Online"] else "待恢复" if f["Enabled"] else "已暂停", ("%d / %d"%(f["Requests"],f.get("Active",0))) if f["Local"] else "—"))
    if items:
        chosen = chosen if chosen in items else next(iter(items))
        rows.focus(chosen)
        rows.selection_set(chosen)
    select()
def toggle_link():
    f = selected()
    if f.get("Local"):
        act("forward-toggle", id=f["ID"], enabled=not f["Enabled"])
def delete_link():
    f = selected()
    if f.get("Local") and messagebox.askyesno("删除链接", "删除后这条固定链接将失效，确定删除？"):
        act("forward-delete", id=f["ID"])
actions = line(relay)
button(actions, "复制链接", lambda:copy(url.get()), True)
button(actions, "复制 /v1", lambda:copy(url.get().rstrip("/")+"/v1") if url.get() else None)
toggle = button(actions, "暂停", toggle_link)
remove = button(actions, "删除", delete_link)
probe_id=None
probe_report=tk.StringVar()
def check_link(models):
    global probe_id
    f=selected()
    if f.get("Online"):
        probe_id=f["ID"]
        probe_report.set("正在通过飞牛检测服务…")
        task_action("forward-probe", id=probe_id, models=models)
checks=ttk.Frame(relay)
checks.pack(fill="x")
check_http=button(checks,"检测 HTTP",lambda:check_link(False))
check_models=button(checks,"检测模型",lambda:check_link(True))
def toggle_watch():
    row=selected()
    if row:
        task_action("forward-watch",Generation=current["Generation"],id=row["ID"],enabled=not row.get("Watching"))
def devices():
    win=tk.Toplevel(root)
    win.title("网关设备")
    win.transient(root)
    area=ttk.Frame(win,padding=16)
    area.pack(fill="both",expand=True)
    online=current.get("Devices") or []
    gen=current.get("Generation",0)
    name=field(area,"本机名称（同一账号可见，留空使用临时名称）",current.get("DeviceName") or "")
    def apply_name():
        task_action("device-name",Name=name.get(),Generation=gen)
        win.destroy()
    controls=line(area)
    save=button(controls,"保存名称",apply_name,True)
    button(controls,"关闭全部监测",lambda:task_action("watch-clear",Generation=gen))
    if not online:
        name.configure(state="disabled")
        save.configure(state="disabled")
        explain(area,"登录飞牛 0.4.4 后可查看在线设备和设置名称。")
    else:
        view=ttk.Treeview(area,columns=("name","transport","count"),show="headings",height=6)
        for key,title in (("name","在线设备"),("transport","连接"),("count","服务数")):
            view.heading(key,text=title)
            view.column(key,width=172 if key=="name" else 108)
        def refresh_devices(previous=None):
            if not current.get("Online") or current.get("Generation") != gen:
                win.destroy()
                return
            latest=current.get("Devices") or []
            if latest!=previous:
                view.delete(*view.get_children())
                for item in latest:
                    view.insert("","end",values=(("本机 · " if item["Local"] else "")+item["Name"],"WebSocket" if item["Transport"]=="ws" else "HTTP 备用",item["Services"]))
            win.after(1000,lambda:refresh_devices(latest))
        view.pack(fill="both",expand=True)
        refresh_devices()
    win.grab_set()
watch=button(checks,"开启监测",toggle_watch)
button(checks,"网关设备",devices)
monitor_text=tk.StringVar()
ttk.Label(relay,textvariable=monitor_text,wraplength=630).pack(anchor="w",pady=(5,0))
ttk.Label(relay,textvariable=probe_report,wraplength=630).pack(anchor="w")
scope_box=ttk.Combobox(actions,values=("全部链接","本机提供","其他电脑","已暂停"),textvariable=scope,width=10,state="readonly")
scope_box.pack(side="right")
scope_box.bind("<<ComboboxSelected>>",lambda e:update_links(current.get("Forwards",[])))
rows.bind("<<TreeviewSelect>>",select)
select()
ttk.Label(relay,text="同一飞牛账号可访问此端口的全部接口。模型客户端可用「复制 /v1」。").pack(anchor="w")

def catalog(uid, rows):
    names.clear()
    descriptions.clear()
    formats.clear()
    for item in rows:
        raw = item["Name"]
        owner = item.get("Owner") if item.get("Shared") else uid
        if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}", raw) or not re.fullmatch(r"[1-9][0-9]{0,9}", owner or ""):
            continue
        name = owner+"/"+raw if item.get("Shared") else raw
        if item.get("State") != "trash":
            formats[name] = "SHA-256" if item.get("ObjectFormat") == "sha256" else "SHA-1"
            descriptions[name] = item.get("Description","")
            if item.get("Shared"):
                formats[name] += " · 协作 · " + {"write":"读写","discuss":"讨论"}.get(item.get("Role"),"只读")
            names[name] = "/git/" + owner + "/" + raw + ".git"
    filter_projects()

def handle(action, data, error):
    global waiting
    if action=="forward-probe":
        if data["ID"]==selected().get("ID") and selected().get("Online"):
            probe_report.set("检测中断，请检查连接。" if error else data["Report"])
        return
    if error:
        message.set(error)
        if action == "catalog" and current.get("Online"):
            catalog("", [])
            message.set("未获得仓库列表，请检查连接后刷新。")
        return
    if action=="diagnose":
        report.set(data["Report"])
        copy_report.configure(state="normal")
        return
    if action.startswith("task-"):
        show_tasks(data)
        if action!="task-list":
            message.set("下载任务已更新")
        return
    if action not in ("status", "forward-list"):
        message.set("本机服务  ·  " + address)
    if action == "catalog":
        catalog(data["uid"], data["repositories"])
        return
    online = current.get("Online")
    changed = data["Online"]!=online or data.get("Generation")!=current.get("Generation")
    if data.get("Rate")!=current.get("Rate") or action=="bandwidth":
        speed=data.get("Rate",0)
        rate.set(str(speed))
        rate_hint.set(("当前上限 %d KiB/s"%speed if speed else "当前不限速")+"  ·  本端口生效，Git 查询和模型流优先")
    current.update(data)
    if changed:
        report.set("连接状态已变化，请重新检查。")
        probe_report.set("")
        copy_report.configure(state="disabled")
        if tabs.select()==str(diagnostics):
            diagnose()
    if data.get("Redirect"):
        webbrowser.open(data["Redirect"])
    if action == "wait-device":
        webbrowser.open(entry)
        message.set("请在飞牛网页打开 FnGit Link，点击电脑图标，选择发送到 Linux 助手。")
    if waiting and data.get("Offer"):
        waiting = False
        if messagebox.askyesno("确认设备地址", "请核对当前登录的飞牛设备地址。\n"+data["Offer"]+"\n确认连接这台设备？",default="no"):
            act("connect",url=data["Offer"])
        else:
            act("disconnect")
        return
    if action == "forward-add":
        target.delete(0,"end")
        label.delete(0,"end")
    update_links(data.get("Forwards",[]))
    if data.get("Warning"):
        message.set(data["Warning"])
    host.configure(state="disabled" if data["Online"] else "normal")
    status.set("● 已连接飞牛" if data["Online"] else "未连接")
    if data["Online"] and changed:
        catalog("", [])
        remember(entry, data["Origin"], True)
        task_action("catalog")
    if not data["Online"]:
        catalog("", [])

def poll():
    global pending
    if not results.empty():
        result = results.get()
        pending -= 1
        handle(*result)
    root.after(90,poll)
ticks = 0
def tick():
    global ticks
    ticks += 1
    if tabs.select()==str(downloads) and not pending:
        task_action("task-list")
        task_action("status")
    else:
        act("forward-list" if ticks%3 == 0 and tabs.select() == str(relay) and current.get("Online") else "status")
    root.after(2400,tick)
if minimized:
    root.iconify()
poll()
if saved.get("auto") and host.get():
    login(True)
tick()
root.mainloop()
