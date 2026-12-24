(function () {
  'use strict';
  var STORAGE_KEY = 'fb.lang';
  var EN = {
  "禅模式": "Zen",
  "退出禅模式（Alt+Z）": "Exit Zen (Alt+Z)",
  "禅模式：只保留双栏文件与传输（Alt+Z）": "Zen mode: dual-pane files & transfer only (Alt+Z)",
  "进入禅模式": "Enter Zen mode",
  "退出禅模式": "Exit Zen mode",
  "AI 传输": "AI Transfer",
  "AI 助手": "AI Assistant",
  "AI 对比目录": "AI Compare",
  "AI 工作流": "AI Workflow",
  "AI 把搜索需求转换成关键词/扩展名，后端递归扫描文件名与常见文本文件内容（有数量上限）。": "AI turns your search request into keywords/extensions; the backend recursively scans filenames and common text-file contents (with limits).",
  "AI 搜索": "AI Search",
  "AI 改名": "AI Rename",
  "AI 根据当前目录列表生成 Markdown 说明文档，可保存到当前目录。": "AI generates a Markdown document describing the current directory, which can be saved to it.",
  "AI 清理建议": "AI Cleanup Advice",
  "AI 生成": "AI Generate",
  "AI 生成重命名映射预览，确认后逐个调用重命名；只允许同目录内改名，不会移动目录。": "AI generates a rename mapping preview; after confirmation items are renamed one by one within the same directory (no moving).",
  "AI 目录": "AI Directory",
  "AI 筛选": "AI Filter",
  "AI 结果": "AI Result",
  "AI 给出“子目录 → 文件列表”整理方案，预览确认后创建目录并移动文件（仅当前目录内文件）。": "AI proposes a “subfolder → file list” layout; after preview confirmation it creates folders and moves files (within the current directory only).",
  "AI 解读": "AI Explain",
  "AI 设置": "AI Settings",
  "AI 起名": "AI Naming",
  "Ollama / 本地内网模型（OpenAI 兼容端点）": "Ollama / local intranet model (OpenAI-compatible endpoint)",
  "OpenAI 兼容 API（云端，需要 API Key）": "OpenAI-compatible API (cloud, requires API Key)",
  "SSH 文件侠客": "SSH File Ranger",
  "上传": "Upload",
  "下载": "Download",
  "不限": "Unlimited",
  "为选中项生成命名建议": "Suggest names for selected items",
  "主机": "Host",
  "书签": "Bookmarks",
  "从": "From",
  "从指定面板当前目录条目中按描述选中文件（不会自动删除，只改变勾选状态）。": "Select files in the current directory by description (only toggles checkboxes, never deletes).",
  "从本机剪贴板粘贴": "Paste from local clipboard",
  "仪表盘": "Dashboard",
  "任务中心": "Task Center",
  "任务历史": "Task History",
  "任务队列": "Task Queue",
  "传输": "Transfer",
  "传输仪表盘": "Transfer Dashboard",
  "传输历史": "Transfer History",
  "传输篮": "Transfer Basket",
  "传输设置": "Transfer Settings",
  "保存": "Save",
  "保存到共享剪贴板": "Save to Shared Clipboard",
  "保存到当前目录": "Save to Current Directory",
  "保存定时任务": "Save Scheduled Task",
  "保存设置": "Save Settings",
  "修改时间": "Modified",
  "先在列表里选中一个文件（压缩包、日志、文档均可），AI 给出 3 个更清晰的命名建议，可一键重命名。": "Select a file in the list (archive, log, or document); AI suggests 3 clearer names and you can rename in one click.",
  "全部操作": "All Actions",
  "全部状态": "All Statuses",
  "共享剪贴板": "Shared Clipboard",
  "关闭": "Close",
  "关闭深度思考/推理（推荐）": "Disable deep thinking/reasoning (recommended)",
  "准备中…": "Preparing…",
  "分析大文件与重复文件": "Analyze Large & Duplicate Files",
  "删书签": "Delete Bookmark",
  "删除": "Delete",
  "删除收藏": "Delete Favorite",
  "刷新": "Refresh",
  "刷新读取": "Reload",
  "前往": "Go",
  "剪贴板": "Clipboard",
  "加书签": "Add Bookmark",
  "加篮": "Add",
  "压缩": "Compress",
  "压缩传输": "Stream Compressed",
  "取消": "Cancel",
  "右侧": "Right",
  "右侧 → 左侧": "Right → Left",
  "右侧：": "Right:",
  "同步与校验": "Sync & Verify",
  "名称": "Name",
  "启用全速时段": "Enable Full-speed Window",
  "命令": "Command",
  "在这里暂存文本，同一服务上的其他浏览器/设备打开「剪贴板」即可看到并取走；也可以在任意位置按 Ctrl+V 直接粘贴截图上传到当前聚焦面板的当前目录。": "Drop text here; other browsers/devices on this service can open Clipboard to view and take it. You can also press Ctrl+V anywhere to upload a pasted screenshot to the focused pane's current directory.",
  "增量同步": "Incremental Sync",
  "增量同步（跳过未变化文件）": "Incremental sync (skip unchanged files)",
  "复制到本机剪贴板": "Copy to Local Clipboard",
  "大小": "Size",
  "大文件与重复分析": "Large File & Duplicate Analysis",
  "大文件与重复文件": "Large & Duplicate Files",
  "失败": "Failed",
  "完成时播放提示音": "Play sound when done",
  "定时同步": "Scheduled Sync",
  "定时限速": "Scheduled Speed Limit",
  "实时速度": "Live Speed",
  "实时速度曲线（最近 60 个采样）": "Live speed chart (last 60 samples)",
  "密码": "Password",
  "对比左右面板当前目录（新增/修改/类型冲突/目标多余），由 AI 总结差异并给同步建议；可一键生成镜像同步任务（删除目标端多余项前会二次确认）。": "Compare left/right current directories (added/modified/type conflicts/extra on target); AI summarizes differences and suggests sync actions, and can create a mirror sync task (extra target items require confirmation before deletion).",
  "对比并生成 AI 建议": "Compare & Get AI Advice",
  "导出全部": "Export All",
  "导出结果": "Export Result",
  "尾部跟随（tail 200 行）": "Tail follow (last 200 lines)",
  "工作流": "Workflow",
  "左侧": "Left",
  "左侧 → 右侧": "Left → Right",
  "左侧：": "Left:",
  "差异高亮": "Diff Highlight",
  "已取消": "Cancelled",
  "已完成": "Completed",
  "并发数": "Concurrency",
  "应用整理": "Apply Organization",
  "应用重命名": "Apply Rename",
  "当前与排队": "Active & Queued",
  "当前任务": "Current Task",
  "执行": "Run",
  "批量重命名建议": "Batch Rename Suggestions",
  "提示：完成时会播放提示音并展示庆祝动画；浏览器标签页标题、图标和 PWA 角标也会显示实时进度/速率。": "Tip: a sound and celebration animation play on completion; the tab title, icon and PWA badge also show live progress/speed.",
  "操作": "Action",
  "操作审计": "Audit Log",
  "收起": "Collapse",
  "文件内容语义搜索": "Semantic File Search",
  "文件助手": "File Assistant",
  "文件查看": "File Viewer",
  "文件管家": "File Manager",
  "断开连接": "Disconnect",
  "断点续传": "Resume Transfer",
  "新建定时同步": "New Scheduled Sync",
  "新建文件": "New file",
  "新建目录": "New Folder",
  "方向": "Direction",
  "智能筛选当前列表": "Smart Filter Current List",
  "暂停": "Pause",
  "暂无任务": "No tasks yet",
  "暂无历史": "No history yet",
  "暂无定时同步": "No scheduled syncs",
  "暂无审计记录": "No audit records",
  "暂无收藏连接": "No favorite connections",
  "更多操作": "More Actions",
  "服务类型": "Service Type",
  "未连接": "Not connected",
  "权限": "Permissions",
  "校验": "Verify",
  "模型名称": "Model Name",
  "测试连接": "Test Connection",
  "清空": "Clear",
  "清空全部": "Clear All",
  "清空历史": "Clear History",
  "清除已保存的 API Key": "Clear Saved API Key",
  "源目录": "Source Directory",
  "生成传输计划": "Generate Transfer Plan",
  "生成工作流": "Generate Workflow",
  "生成整理方案": "Generate Organization Plan",
  "生成目录说明": "Generate Directory Doc",
  "生成说明文档": "Generate Document",
  "生成重命名建议": "Generate Rename Suggestions",
  "用户": "User",
  "用自然语言描述要传到对侧当前目录的内容，AI 会生成传输计划供预览确认，不会直接执行。": "Describe what to transfer to the other pane's current directory in natural language; AI creates a plan for preview and confirmation, and never executes automatically.",
  "目录对比": "Directory Compare",
  "目录说明文档": "Directory Documentation",
  "目录配对": "Directory Pairs",
  "目标目录": "Target directory",
  "私钥": "Private Key",
  "私钥口令（可选）": "Passphrase (optional)",
  "移动": "Move",
  "移动会删除已传输的源文件；镜像会清理目标端多余的文件。": "Move deletes transferred source files; Mirror removes extra files on the target.",
  "空目录": "Empty folder",
  "空闲": "Idle",
  "端口": "Port",
  "筛选": "Filter",
  "筛选 / 重命名 / 搜索": "Filter / Rename / Search",
  "筛选并选中": "Filter & Select",
  "统计": "Stats",
  "编辑保存": "Edit & Save",
  "自动归类整理": "Auto Organize",
  "自动重命名": "Auto Rename",
  "至": "to",
  "覆盖": "Overwrite",
  "解压": "Extract",
  "认证方式": "Authentication",
  "记住密码": "Remember password",
  "该时段不限速，其余时间按顶栏限速值执行（同时作用于上传/下载）": "No speed limit during this window; outside it the top-bar limit applies (to uploads and downloads).",
  "跳过": "Skip",
  "输入命令后按回车执行（一次性非交互命令，超时默认 60 秒）": "Type a command and press Enter (one-off non-interactive command, default timeout 60s).",
  "进度": "Progress",
  "远程命令": "Remote Command",
  "远程桌面": "Remote Desktop",
  "连接": "Connect",
  "连接 SSH 主机": "Connect to SSH Host",
  "递归扫描当前目录，统计大文件 Top 10 与大小+内容哈希相同的重复组，并可让 AI 给出清理建议（不会自动删除）。": "Recursively scan the current directory for Top 10 large files and duplicate groups with identical size and content hash; AI can suggest cleanup (no automatic deletion).",
  "通知": "Notifications",
  "部分失败": "Partially failed",
  "重名处理": "Name Conflict",
  "重命名": "Rename",
  "重置": "Reset",
  "错误详情": "Error Details",
  "镜像": "Mirror",
  "镜像同步（删除目标端多余文件）": "Mirror sync (delete extra target files)",
  "镜像：右侧 → 左侧": "Mirror: Right → Left",
  "镜像：左侧 → 右侧": "Mirror: Left → Right",
  "间隔（分钟）": "Interval (minutes)",
  "队列": "Queue",
  "限速": "Speed Limit",
  "隐藏文件": "Hidden Files",
  "面板": "Pane",
  "从右向左传输": "Transfer from right to left",
  "从左向右传输": "Transfer from left to right",
  "任务中心视图": "Task center view",
  "任务状态": "Task status",
  "传输选项": "Transfer options",
  "关闭任务中心": "Close task center",
  "审计关键词": "Audit keyword",
  "工具": "Tools",
  "搜索传输历史": "Search transfer history",
  "操作类型": "Action type",
  "机器": "Machine",
  "SSH 登录密码": "SSH password",
  "例如 10.30.36.168": "e.g. 10.30.36.168",
  "例如 10.30.36.181": "e.g. 10.30.36.181",
  "例如 deepseek-chat、qwen2.5:7b": "e.g. deepseek-chat, qwen2.5:7b",
  "例如：把左侧 *.log 文件传到右侧新建的 backup 子目录，开启校验和增量，完成后通知我备份完成": "e.g. Transfer *.log files on the left to a new backup folder on the right with verify and incremental on, then notify me",
  "例如：把左侧当前目录所有 .log 文件传到右侧，排除 *.gz，增量同步；或：把文件夹 folder 镜像同步到右侧": "e.g. Transfer all .log files from the left to the right, exclude *.gz, incremental sync; or mirror folder “folder” to the right",
  "例如：按文件类型归类：日志、文档、压缩包、其他": "e.g. Organize by type: logs, documents, archives, other",
  "例如：查找包含 error 或报错的日志": "e.g. Find logs containing error",
  "例如：给所有 .txt 文件名加前缀 archived_": "e.g. Add prefix archived_ to all .txt files",
  "例如：选中所有日志和大于 1MB 的文件": "e.g. Select all logs and files larger than 1MB",
  "可选：补充说明用途，例如“这是数据库月度备份包”": "Optional: note the purpose, e.g. “Monthly database backup”",
  "按名称过滤…": "Filter by name…",
  "排除: .git,*.log": "Exclude: .git,*.log",
  "搜索主机、文件或目标路径": "Search host, file or target path",
  "搜索路径、操作或详情": "Search path, action or details",
  "用户名": "Username",
  "用户名、主机或端口": "Username, host or port",
  "留空表示不修改已保存的 Key": "Leave blank to keep the saved Key",
  "私钥未加密可留空": "Leave blank if key is unencrypted",
  "输入命令后回车执行，例如 df -h": "Type a command and press Enter, e.g. df -h",
  "输入或粘贴文本，点击“保存到共享剪贴板”": "Type or paste text, then click Save to Shared Clipboard",
  "输入路径后回车（支持 ~）": "Enter path and press Enter (~ supported)",
  "tar+gzip 流式打包传输，适合大量小文件；不适用并发/断点续传/校验": "Streaming tar+gzip transfer, ideal for many small files; not compatible with concurrency/resume/verify",
  "上一级": "Parent folder",
  "上传文件（同名文件将被覆盖）": "Upload files (same-name files will be overwritten)",
  "任务结束弹出浏览器桌面通知（首次使用需允许通知权限）": "Show a browser desktop notification when a task finishes (requires notification permission)",
  "任务队列、定时同步、传输历史和审计": "Task queue, scheduled sync, transfer history and audit",
  "传输完成后播放提示音（浏览器需要先与页面交互）": "Play a sound when transfer completes (browser requires page interaction first)",
  "传输完成后比对两端 SHA-256（大文件会额外读取两遍）": "Compare SHA-256 on both ends after transfer (large files are read twice extra)",
  "保存左右两侧常用目录组合，一键同时打开": "Save common left/right directory pairs and reopen both with one click",
  "修改选中项目的权限": "Change permissions of selected items",
  "全选/取消全选": "Select all / deselect all",
  "共享文本，Ctrl+V 粘贴截图上传": "Share text; Ctrl+V pastes and uploads screenshots",
  "关闭（Esc）": "Close (Esc)",
  "创建目录、传输、完成通知": "Create folders, transfer, completion notification",
  "删除当前选中的收藏连接": "Delete selected favorite connection",
  "删除选中的书签": "Delete selected bookmark",
  "删除选中的项目": "Delete selected items",
  "勾选后把登录密码/私钥口令保存在浏览器本地，刷新后自动回填；仅建议在本机使用，取消勾选会清除已保存的密码": "Save password/passphrase locally in the browser and autofill on refresh; use only on trusted machines; unchecking clears saved passwords",
  "右侧目录作为源，左侧当前目录镜像为与右侧一致": "Use the right directory as source and mirror the left current directory to match it",
  "同时传输的文件数量（压缩打包时固定为单流）": "Number of files transferred concurrently (fixed to one stream when compressed)",
  "在当前机器执行 Shell 命令": "Run a Shell command on the current machine",
  "在当前目录新建空白文件": "Create a blank file in the current directory",
  "复用未传完的 .filebridge-part 临时文件，完成后自动改名": "Reuse unfinished .filebridge-part temp files and rename on completion",
  "对 deepseek-flash 等混合推理模型关闭深度思考，避免推理 token 耗尽输出预算导致返回空内容；若使用官方非推理模型或网关不识别该参数会自动忽略": "Disable deep thinking for hybrid reasoning models such as deepseek-flash to avoid empty output from reasoning tokens; ignored for non-reasoning models or unsupported gateways",
  "对比两侧当前目录的同名文件": "Compare same-name files in both current directories",
  "将编辑后的内容写回远端文件": "Write edited content back to the remote file",
  "左侧目录作为源，右侧当前目录镜像为与左侧一致": "Use the left directory as source and mirror the right current directory to match it",
  "当前任务总带宽限制（所有并行文件共享）": "Total bandwidth limit for current tasks (shared by all parallel files)",
  "把右侧选中的文件或目录传到左侧当前目录": "Transfer selected right items to the left current directory",
  "把左侧选中的文件或目录传到右侧当前目录": "Transfer selected left items to the right current directory",
  "把当前目录加入书签": "Bookmark current directory",
  "把选中项加入传输篮，可跨目录收集后统一发送": "Add selected items to Transfer Basket and send them together later",
  "把选中项目压缩为 zip / tar.gz": "Compress selected items to zip / tar.gz",
  "按固定间隔把一侧目录同步到另一侧": "Sync one directory to the other at a fixed interval",
  "按当前方向、目录和已选文件生成传输计划": "Generate a transfer plan from current direction, directories and selected files",
  "显示以点开头的隐藏文件": "Show hidden files starting with a dot",
  "暂停或继续当前任务": "Pause or resume current task",
  "查看实时速率和传输进度": "View live speed and transfer progress",
  "每 2 秒读取文件末尾 200 行": "Read the last 200 lines every 2 seconds",
  "点击按修改时间排序": "Click to sort by modified time",
  "点击按名称排序": "Click to sort by name",
  "点击按大小排序": "Click to sort by size",
  "用 AI 解读当前文件/日志内容（会发送当前可见文本片段）": "Use AI to explain the current file/log (sends visible text excerpt)",
  "用自然语言描述需求，AI 生成命令后填入输入框（不会自动执行）": "Describe your need in natural language; AI fills the command into the input (not executed automatically)",
  "目录书签": "Directory Bookmarks",
  "目录传输时跳过匹配的文件/目录，逗号或空格分隔，支持 * 通配符，如 .git,node_modules,*.log": "Skip matching files/folders during directory transfer; comma or space separated, * wildcard supported, e.g. .git,node_modules,*.log",
  "目标端已有同名文件且大小与修改时间一致时跳过": "Skip when the target already has a same-name file with same size and modified time",
  "移动模式：文件成功传到对端后删除源文件（源目录清空后一并删除）": "Move mode: delete source files after successful transfer (source folder removed when emptied)",
  "统计选中项目的总大小": "Calculate total size of selected items",
  "自然语言选中当前目录的文件": "Select files in current directory by natural language",
  "解压选中的压缩包": "Extract selected archive",
  "跨目录收集文件后统一发送": "Collect files across directories and send together",
  "远程查看和控制该机器的桌面（类似 ToDesk 的远程桌面）": "View and control this machine's desktop remotely (ToDesk-like remote desktop)",
  "递归搜索文件名和文本内容": "Recursively search filenames and text content",
  "重命名选中的单个项目": "Rename the selected single item",
  "镜像同步：完成后删除目标端在源端不存在的文件和目录（强制覆盖同名项）": "Mirror sync: delete target files/folders absent on source when done (force overwrite same-name items)",
  "页面打开期间由浏览器按间隔自动提交任务；断网或未连接时会跳过本次": "Automatically submit tasks at the interval while the page is open; skipped when offline or disconnected",
  "https://api.deepseek.com/v1 或 http://127.0.0.1:11434/v1": "https://api.deepseek.com/v1 or http://127.0.0.1:11434/v1",
  "传输中": "Transferring",
  "等待中": "Waiting",
  "排队中": "Queued",
  "已暂停": "Paused",
  "已停止": "Stopped",
  "已跳过": "Skipped",
  "错误": "Error",
  "完成": "Done",
  "已重命名为": "Renamed to",
  "已删除": "Deleted",
  "已复制": "Copied",
  "已复制到剪贴板": "Copied to clipboard",
  "已同步": "Synced",
  "操作成功": "Operation succeeded",
  "连接已断开": "Connection lost",
  "已取消传输": "Transfer cancelled",
  "正在上传，请稍候": "Uploading, please wait…",
  "正在上传文件，请稍候": "Uploading files, please wait…",
  "尚无": "None",
  "无": "None",
  "项": "items",
  "个": "items",
  "上传完成": "Upload complete",
  "下载完成": "Download complete",
  "传输任务已开始": "Transfer started",
  "暂无内容": "No content",
  "文件不存在": "File not found",
  "请先连接": "Please connect first",
  "请先连接双栏": "Please connect both panes first",
  "请先连接左右两侧": "Please connect both sides first",
  "请先连接两台机器": "Please connect both machines first",
  "请先连接该机器": "Please connect to this machine first",
  "请先选择文件": "Please select a file first",
  "请先连接目标侧主机": "Please connect to the target host first",
  "名称不能为空": "Name cannot be empty",
  "名称不能包含 /": "Name cannot contain /",
  "文件名不合法": "Invalid file name",
  "目录名不合法": "Invalid folder name",
  "当前没有可解读的文本": "No text to explain",
  "当前文件尚未巡检": "Current file has not been inspected",
  "当前有任务进行中，请稍候": "A task is running, please wait",
  "当前有任务进行中，请等待后再执行工作流": "A task is running, please wait before running the workflow",
  "当前有任务进行中，请等待后再提交": "A task is running, please wait before submitting",
  "当前有任务进行中，请等待后再提交计划": "A task is running, please wait before submitting a plan",
  "当前有任务进行中，请等待完成后再上传": "A task is running, please wait before uploading",
  "当前有传输任务进行中，请稍后再粘贴截图": "A transfer is running, please paste screenshots later",
  "有传输任务进行中，请等待完成或取消后再上传": "A transfer is running, please wait or cancel before uploading",
  "正在上传，请稍后再试": "Uploading, please try again later",
  "正在上传，定时同步": "Uploading; scheduled sync",
  "该操作正在处理中，请稍后再试": "Operation in progress, try again later",
  "请先勾选差异行": "Please check diff lines first",
  "请先勾选要传输的文件或目录": "Please select files or folders to transfer",
  "请先勾选要加入传输篮的项目": "Please select items to add to the basket",
  "请先勾选要压缩的项目": "Please select items to compress",
  "请先勾选要发送的项目": "Please select items to send",
  "请先勾选要统计的项目": "Please select items to calculate",
  "请先选择要由 AI 起名/改名的文件": "Please select a file for AI naming/renaming",
  "请只选中一个项目再重命名": "Please select exactly one item to rename",
  "请只选中一个项目再修改权限": "Please select exactly one item to change permissions",
  "请填写源目录和目标目录": "Please fill in source and target directories",
  "请填写目标目录": "Please fill in the target directory",
  "请至少保留一项变更，或点取消放弃传输": "Keep at least one change, or cancel to abort",
  "请选中一个 zip / tar / tar.gz 压缩包再解压": "Please select a zip / tar / tar.gz archive to extract",
  "请先开启日志实时跟随": "Please enable live log following first",
  "请先打开文件": "Please open a file first",
  "请先重新连接保存时的会话": "Please reconnect the saved session first",
  "请先重新连接源主机": "Please reconnect the source host",
  "请先连接该机器再拖拽上传": "Please connect this machine before drag-uploading",
  "请先连接左右两侧机器再创建定时同步": "Please connect both machines before creating a scheduled sync",
  "请先连接原机器": "Please reconnect the original machine",
  "请先连接目标机": "Please connect the target machine",
  "请先连接左右两侧机器": "Please connect both machines first",
  "文件已切换，请重新预览": "File changed, please preview again",
  "编辑内容已变化，请重新预览": "Content changed, please preview again",
  "压缩包中没有可提取的普通文件": "No regular files to extract from the archive",
  "压缩包名称不合法": "Invalid archive name",
  "复制失败": "Copy failed",
  "暂无工作空间": "No workspace yet",
  "工作空间已保存": "Workspace saved",
  "已保存目录配对：": "Saved directory pair: ",
  "已删除书签": "Bookmark deleted",
  "已删除定时同步": "Scheduled sync deleted",
  "已删除收藏": "Favorite deleted",
  "已加入书签：": "Bookmarked: ",
  "已加入队列（第 ": "Queued (position ",
  "已重新提交到队列（第 ": "Re-submitted to queue (position ",
  "已提交传输": "Transfer submitted",
  "已提交镜像同步任务": "Mirror sync task submitted",
  "已重新提交传输": "Transfer resubmitted",
  "已同时打开目录配对：": "Opened directory pair: ",
  "已保存到共享剪贴板": "Saved to shared clipboard",
  "共享剪贴板已清空": "Shared clipboard cleared",
  "历史已清空": "History cleared",
  "审计记录已清空": "Audit log cleared",
  "已解压 ": "Extracted ",
  "已提取 ": "Extracted ",
  "已压缩为 ": "Compressed to ",
  "已重命名 ": "Renamed ",
  "已重命名为 ": "Renamed to ",
  "已创建文件：": "File created: ",
  "已创建目录：": "Folder created: ",
  "已创建 ": "Created ",
  "个目录": "folders",
  "已恢复 ": "Restored ",
  "个文件": "files",
  "个失败": "failed",
  "，剩余 ": ", remaining ",
  "项可再次撤销": " item(s) can be undone again",
  "已撤销 ": "Undone ",
  "已应用": "Applied",
  "已应用到编辑区，点击“保存”后才会写入文件": "Applied to editor; click Save to write the file",
  "已定位到目录并选中：": "Located and selected: ",
  "已开启记住密码：密码/口令将保存在浏览器本地": "Remember password enabled: saved locally in this browser",
  "已关闭记住密码，已清除本地保存的密码/口令": "Remember password disabled; local password/passphrase cleared",
  "上次浏览的目录不存在，已回到主目录": "Last visited directory no longer exists; returned to home",
  "不能粘贴到原目录或自身内部": "Cannot paste into the original directory or inside itself",
  "两侧机器都需要处于连接状态": "Both machines must be connected",
  "传输篮内存在重复目标路径：": "Duplicate target path in basket: ",
  "源与目标是同一路径：": "Source and target are the same path: ",
  "源会话已失效": "Source session expired",
  "已超出联动根目录": "Outside the linked root directory",
  "未检测到可上传的文件": "No uploadable files detected",
  "读取拖拽内容失败：": "Failed to read dropped content: ",
  "提交传输失败：": "Failed to submit transfer: ",
  "提交失败：": "Submit failed: ",
  "撤销失败：": "Undo failed: ",
  "重新提交失败：": "Resubmit failed: ",
  "定时同步提交失败：": "Failed to submit scheduled sync: ",
  "目录创建失败：": "Failed to create folder: ",
  "读取目录时光机失败：": "Failed to load time machine: ",
  "权限已修改为 ": "Permissions changed to ",
  "远程桌面组件尚未加载，请刷新页面后重试": "Remote desktop component not loaded; refresh and retry",
  "AI 设置已保存": "AI settings saved",
  "AI 传输计划已提交到队列": "AI transfer plan submitted to queue",
  "AI 起名需要且只支持选中一个文件": "AI naming requires exactly one selected file",
  "AI 整理完成：成功移动 ": "AI organization finished: moved ",
  "AI 重命名完成：成功 ": "AI rename finished: renamed ",
  "，失败 ": ", failed ",
  "每次最多改名 300 项，请分批选择": "Up to 300 renames per batch; please select in batches",
  "选中项名称过长，请减少选择或直接使用传输箭头": "Selection too large; reduce selection or use transfer arrows",
  "运维任务完成": "Maintenance task completed",
  "运维操作未完成": "Maintenance operation incomplete",
  "暂无回收或版本记录": "No recycle or version records",
  "目录时光机 · ": "Directory Time Machine · ",
  "回收站与版本": "Recycle Bin & Versions",
  "撤销中…": "Undoing…",
  "已撤销": "Undone",
  "保留": "Keep",
  "忽略": "Ignore",
  "新增": "Added",
  "修改": "Modified",
  "未变": "Unchanged",
  "仅目标端存在": "Target only",
  "内容不同": "Content differs",
  "大小不同": "Size differs",
  "仅源端存在": "Source only",
  "类型冲突": "Type conflict",
  "目录": "Folder",
  "文件": "File",
  "链接": "Link",
  "其他": "Other",
  "未知": "Unknown",
  "浅色": "Light",
  "深色": "Dark",
  "跟随系统": "System",
  "主题": "Theme",
  "视图": "View",
  "专注模式": "Focus Mode",
  "退出专注": "Exit Focus",
  "保存布局": "Save Layout",
  "恢复布局": "Restore Layout",
  "保存中…": "Saving…",
  "加载中…": "Loading…",
  "加载失败": "Load failed",
  "测试失败：": "Test failed: ",
  "测试连接中…": "Testing connection…",
  "确认": "Confirm",
  "确认执行": "Confirm",
  "确认执行（": "Confirm (",
  "执行撤销": "Undo",
  "执行撤销（": "Undo (",
  "撤销": "Undo",
  "重试": "Retry",
  "查看": "View",
  "查看差异": "View diff",
  "关闭预览": "Close Preview",
  "应用到编辑区（不保存）": "Apply to Editor (not saved)",
  "加入传输篮": "Add to Basket",
  "从传输篮移除": "Remove from Basket",
  "清空传输篮": "Clear Basket",
  "发送选中项": "Send Selected",
  "发送选中项（": "Send Selected (",
  "发送中 · ": "Sending · ",
  "接收中 · ": "Receiving · ",
  "待执行": "Pending",
  "正在执行": "Running",
  "无冲突": "No conflict",
  "未设置": "Not set",
  "当前目录": "Current directory",
  "原文件名": "Original name",
  "新文件名": "New name",
  "文件名：": "File name: ",
  "来源 IP：": "Source IP: ",
  "目标机器：": "Target machine: ",
  "请先在": "Please first ",
  "无任务": "No task",
  "启动": "Start",
  "停止": "Stop",
  "开始": "Start",
  "成功": "Success",
  "全部": "All",
  "按名称排序": "Sort by name",
  "按大小排序": "Sort by size",
  "按时间排序": "Sort by time",
  "全选": "Select all",
  "取消全选": "Deselect all",
  "复制路径": "Copy path",
  "刷新目录": "Refresh directory",
  "返回上级": "Go up",
  "新建": "New",
  "新建文件夹": "New folder",
  "确认删除": "Confirm delete",
  "确认清空": "Confirm clear",
  "确定": "OK",
  "是": "Yes",
  "否": "No",
  "正在上传": "Uploading",
  "正在下载": "Downloading",
  "上传中": "Uploading",
  "下载中": "Downloading",
  "校验中": "Verifying",
  "AI 分析中…": "AI analyzing…",
  "AI 解读中…": "AI explaining…",
  "AI 搜索中…": "AI searching…",
  "AI 生成命令中…": "AI generating command…",
  "AI 任务总结": "AI Task Summary",
  "文件已保存": "File saved",
  "保存失败：": "Save failed: ",
  "提交成功": "Submitted",
  "没有可执行步骤": "No executable steps",
  "目录下没有文件": "No files in directory",
  "请输入搜索需求": "Please enter a search request",
  "请描述重命名规则": "Please describe rename rules",
  "请先对比": "Please compare first",
  "请先连接目标机 ": "Please connect target machine ",
  "文本为空": "Text is empty",
  "文本框为空": "Text area is empty",
  "暂无记录": "No records",
  "无记录": "No records",
  "全部展开": "Expand all",
  "全部收起": "Collapse all",
  "上一页": "Previous",
  "下一页": "Next",
  "每页": "Per page",
  "译文": "Translation",
  "解释": "Explanation",
  "总结": "Summary",
  "建议": "Suggestion",
  "风险": "Risk",
  "说明": "Notes",
  "快捷导航  Ctrl+K": "Quick Nav  Ctrl+K",
  "快捷导航 · 只打开功能": "Quick Nav · open features",
  "双栏联动": "Dual-pane Sync",
  "保存当前左右目录为配对": "Save Current Pair",
  "把当前左右目录保存为一对，下次点一下两侧同时打开。": "Save current left/right directories as a pair to reopen both with one click next time.",
  "+ 新连接": "+ New Connection",
  "文件对比": "File Compare",
  "运维": "Ops",
  "跟随": "Auto",
  "主题、布局与快捷导航": "Theme, layout & quick navigation",
  "当前任务总带宽限制（同时作用于上传/下载限速）": "Total bandwidth limit for current tasks (applies to upload/download limits)",
  "新增连接标签（保留当前标签的会话）": "New connection tab (keeps current tab session)",
  "拖动调整双栏，双击复位": "Drag to resize panes, double-click to reset",
  "双机运维 · Linux": "Dual-host Ops · Linux",
  "日志巡检": "Log Patrol",
  "格式化": "Format",
  "AI 分析": "AI Analysis",
  "JSON 格式化": "Format JSON",
  "YAML 格式化": "Format YAML",
  "XML 格式化": "Format XML",
  "Markdown 预览": "Markdown Preview",
  "日志故障诊断": "Diagnose Log Failure",
  "解释脚本或 SQL": "Explain Script or SQL",
  "翻译报错为中文": "Translate Error to Chinese",
  "为配置添加注释": "Annotate Config",
  "开始巡检": "Start Patrol",
  "暂停巡检": "Pause Patrol",
  "巡检报告": "Patrol Report",
  "开启「尾部跟随」后，每 2 秒扫描新增日志行中的异常": "Enable Tail Follow to scan new log lines for issues every 2 seconds",
  "需先开启「尾部跟随」，巡检期间每 2 秒扫描新增日志行": "Requires Tail Follow; scans new log lines every 2 seconds during patrol",
  "格式化预览": "Format Preview",
  "预览不修改文件；应用后再点“保存”": "Preview does not modify the file; click Save after applying",
  "只读文件，仅预览": "Read-only file, preview only",
  "复制成功": "Copied",
  "已复制文件名": "Filename copied",
  "后台运行": "Running in background",
  "取消任务": "Cancel Task",
  "删除任务": "Delete Task",
  "重试任务": "Retry Task",
  "收藏的连接（选择后填入）": "Saved connections (select to fill)",
  "目录树": "Directory Tree",
  "磁盘占用": "Disk Usage",
  "文件收藏": "File Favorites",
  "AI 批量改名": "AI Batch Rename",
  "释放以上传到当前目录": "Free space to upload to current directory",
  "AI 传输失败诊断": "AI Transfer Failure Diagnosis",
  "校验、缩进或预览当前文件，预览结果直接显示在下方": "Validate, indent or preview the current file; preview appears below",
  "校验并缩进 JSON，在内联预览中核对后可应用": "Validate and indent JSON; review inline before applying",
  "校验并缩进 YAML（简单缩进式），在内联预览中核对后可应用": "Validate and indent YAML (basic indentation); review inline before applying",
  "校验并缩进 XML，在内联预览中核对后可应用": "Validate and indent XML; review inline before applying",
  "渲染标题、列表、代码块、表格与引用": "Render headings, lists, code blocks, tables and quotes",
  "有选中文本时优先发送选中片段，否则发送全文": "Sends selected text first, otherwise the whole content",
  "识别错误、异常与超时，给出排查步骤": "Detect errors, anomalies and timeouts with troubleshooting steps",
  "说明用途、关键语句与风险点": "Explain purpose, key statements and risks",
  "翻译报错信息并解释含义": "Translate error messages and explain them",
  "为配置项逐条补充中文说明": "Add Chinese comments to each config item",
  "按出现次数汇总异常行（当前累计 0 条）": "Summarize anomaly lines by count (0 so far)",
  "AI 命令诊断": "AI Command Diagnosis",
  "一句话描述多步任务，例如“把 *.log 传到右侧 backup 子目录并校验，完成后提示我”。AI 生成「创建目录 → 传输 → 通知」步骤，预览确认后执行。": "Describe a multi-step task in one sentence, e.g. “Transfer *.log to the right backup folder with verification and notify me”. AI builds Create folder → Transfer → Notify steps for preview and confirmation.",
  "支持 OpenAI 兼容接口（DeepSeek、通义、Kimi、OpenAI 等）与本地/内网 Ollama（OpenAI 兼容端点）。API Key 仅保存在服务端本机配置文件（权限 600），页面只显示脱敏提示。": "Supports OpenAI-compatible APIs (DeepSeek, Qwen, Kimi, OpenAI, etc.) and local/intranet Ollama (OpenAI-compatible endpoint). API Key is stored only in the server-side config file (mode 600); the page only shows a masked hint.",
  "监控（间隔 5 秒）": "Monitor (5s interval)",
  "停止监控": "Stop Monitoring",
  "版本与服务对比": "Version & Service Compare",
  "AI 建议": "AI Advice",
  "常用命令 · B": "Common Commands · B",
  "预览执行": "Preview Run",
  "从 A 分发": "Distribute from A",
  "预览分发": "Preview Distribute",
  "部署到 B · 可信 tar.gz → 目标目录/app（须已存在）": "Deploy to B · trusted tar.gz → target/app (must exist)",
  "预留空间 MiB（含包和解压）": "Reserved space MiB (package + extracted)",
  "预览部署": "Preview Deploy",
  "重试并继续": "Retry & Continue",
  "回滚目录（不撤销命令副作用）": "Rollback Directory (does not undo command side effects)",
  "本步后停止": "Stop After This Step",
  "AI 生成失败：": "AI generation failed: ",
  "AI 解读失败：": "AI explain failed: ",
  "AI 调用失败：": "AI request failed: ",
  "扫描失败：": "Scan failed: ",
  "搜索失败：": "Search failed: ",
  "筛选失败：": "Filter failed: ",
  "读取差异失败：": "Failed to read diff: ",
  "读取设置失败：": "Failed to load settings: ",
  "重命名失败：": "Rename failed: ",
  "生成失败：": "Generation failed: ",
  "扫描完成": "Scan complete",
  "扫描目录 ": "Scanning directory ",
  "正在扫描…": "Scanning…",
  "所选目录为空": "Selected directory is empty",
  "当前没有传输任务": "No active transfer",
  "在文件列表勾选项目，点击中间的方向箭头开始传输": "Select items in the file list and click the arrow in the middle to start transferring",
  "当前空闲": "Currently idle",
  "方向：—": "Direction: —",
  "已读取最新内容": "Latest content loaded",
  "跨目录收集，统一发送": "Collect across folders, send together",
  "发送到": "Send to",
  "左侧（A）": "Left (A)",
  "右侧（B）": "Right (B)",
  "请先连接左侧主机": "Please connect the left host first",
  "请先连接右侧主机": "Please connect the right host first",
  "传输篮为空：在文件列表勾选后点“加篮”，或在右键菜单选择“加入传输篮”。": "Basket is empty: check items in the file list and click Add, or choose Add to Basket from the context menu.",
  "左侧 未连接 · 右侧 未连接": "Left Not connected · Right Not connected",
  "左侧对比源：未连接  ↔  右侧对比目标：未连接": "Left source: Not connected  ↔  Right target: Not connected",
  "未连接 → 未连接": "Not connected → Not connected",
  "删": "Del",
  "点击名称同时打开两侧目录": "Click a name to open both directories",
  "记住口令": "Remember passphrase",
  "空目录（可直接拖拽文件或文件夹到面板上传）": "Empty folder (drag files or folders here to upload)",
  "删除这个配对": "Delete this pair",
  "上传文件到当前目录（同名文件将被覆盖）；也可以把本地文件或文件夹直接拖到面板中上传": "Upload files to current directory (same-name files will be overwritten); you can also drag local files or folders onto the pane to upload",
  "切换文件收藏": "Toggle file favorite",
  "切换目录收藏": "Toggle directory bookmark",
  "查看/编辑文件或 tail 日志": "View/edit file or tail log",
  "打开压缩包，选择要提取的文件": "Open archive and choose files to extract",
  "打开": "Open",
  "打开压缩包": "Open Archive",
  "查看/编辑": "View/Edit",
  "下载到本机": "Download to local machine",
  "将文件下载到本机": "Download file to local machine",
  "传输画布": "Transfer Canvas",
  "多机传输画布：机器卡片与路径分发": "Multi-host transfer canvas: machine cards and route distribution"
};
  var HAS_CN = /[\u3400-\u9fff]/;
  var ATTRS = ['title', 'placeholder', 'aria-label', 'alt', 'data-tip'];
  var SKIP_SEL = [
    'script', 'style', 'noscript', 'textarea', 'input', 'pre', 'code', 'svg', 'canvas',
    '[contenteditable]', '[data-no-i18n]',
    '.name-text', '.entry-name', '[data-role="pathInput"]', '[data-role="crumbs"]', '[data-role="directory-line"]',
    '[data-role="viewerText"]', '[data-role="viewerPath"]', '[data-role="viewerAiText"]',
    '[data-role="aiResultText"]', '[data-role="aiDiffResult"]', '[data-role="aiDocPreview"]', '[data-role="aiNameResult"]',
    '[data-role="aiOrgPreview"]', '[data-role="aiPlanPreview"]', '[data-role="aiRenamePreview"]', '[data-role="aiScanResult"]',
    '[data-role="aiScanAdviceText"]', '[data-role="aiSearchResult"]', '[data-role="aiWfPreview"]', '[data-role="termOutput"]',
    '[data-role="clipText"]', '.ai-output', '.ai-mini-output', '.viewer-format-body', '.diff-view', '.markdown-body'
  ].join(',');

  var HEAD_CN = {
    'SSH 文件侠客': 'SSH File Ranger', '传输中': 'Transferring', '等待中': 'Waiting', '已暂停': 'Paused',
    '已取消': 'Cancelled', '失败': 'Failed', '已完成': 'Completed', '部分失败': 'Partially failed'
  };
  var RULES = [
    [/^已进入禅模式，按 Alt\+Z 或点右上角“禅”退出$/, function () { return 'Zen mode on — press Alt+Z to exit'; }],
    [/^已退出禅模式$/, function () { return 'Zen mode off'; }],
    [/^\[排队 (\d+)\] SSH 文件侠客$/, function (m) { return '[Queued ' + m[1] + '] SSH File Ranger'; }],
    [/^\[(\d+)%\]\s*(.+?)((?: \+\d+)?)\s*·\s*SSH 文件侠客$/, function (m) {
      var st = m[2].split(' ').map(function (w) { return HEAD_CN[w] || w; }).join(' ');
      return '[' + m[1] + '%] ' + st + m[3] + ' · SSH File Ranger';
    }],
    [/^(\d+) 个文件恢复为 A 时刻的版本(.*)$/, function (m) { return 'Restore ' + m[1] + ' file(s) to snapshot A' + m[2]; }],
    [/^(.+?) 格式化预览$/, function (m) { return m[1] + ' Format Preview'; }],
    [/^查看：(.+)$/, function (m) { return 'View: ' + m[1]; }],
    [/^编辑：(.+)$/, function (m) { return 'Edit: ' + m[1]; }],
    [/^tail 200 行 · 文件大小 (.+)$/, function (m) { return 'Tail 200 lines · File size ' + m[1]; }],
    [/^二进制文件（(.+)），不支持文本预览$/, function (m) { return 'Binary file (' + m[1] + '); text preview not supported'; }],
    [/^(.+?) · 已截断（只读）$/, function (m) { return m[1] + ' · Truncated (read-only)'; }],
    [/^(.+?) · 可编辑，修改后点保存$/, function (m) { return m[1] + ' · Editable; click Save to write'; }],
    [/^(.+?) · 文件较大（只读）$/, function (m) { return m[1] + ' · Large file (read-only)'; }],
    [/^读取失败：(.+)$/, function (m) { return 'Read failed: ' + m[1]; }],
    [/^已保存 (.+)$/, function (m) { return 'Saved ' + m[1]; }],
    [/^保存失败：(.+)$/, function (m) { return 'Save failed: ' + m[1]; }],
    [/^已加入传输篮 (\d+) 项（共 (\d+) 项）$/, function (m) { return 'Added ' + m[1] + ' of ' + m[2] + ' item(s) to Transfer Basket'; }],
    [/^已加入传输篮 (\d+) 项$/, function (m) { return 'Added ' + m[1] + ' item(s) to Transfer Basket'; }],
    [/^所选项已在传输篮中$/, function () { return 'Selected items are already in Transfer Basket'; }],
    [/^已删除 (\d+) 项$/, function (m) { return 'Deleted ' + m[1] + ' item(s)'; }],
    [/^已创建 (\d+) 个目录$/, function (m) { return 'Created ' + m[1] + ' folder(s)'; }],
    [/^已创建定时同步：每 (\d+) 分钟$/, function (m) { return 'Scheduled sync created: every ' + m[1] + ' min'; }],
    [/^已压缩为 (.+?)（(\d+) 个文件）$/, function (m) { return 'Compressed to ' + m[1] + ' (' + m[2] + ' file(s))'; }],
    [/^已提取 (\d+) 个文件到 (.+)$/, function (m) { return 'Extracted ' + m[1] + ' file(s) to ' + m[2]; }],
    [/^已解压 (\d+) 个文件到 (.+)$/, function (m) { return 'Extracted ' + m[1] + ' file(s) to ' + m[2]; }],
    [/^已恢复 (\d+) 个文件(.*)$/, function (m) { return 'Restored ' + m[1] + ' file(s)' + translateSuffix(m[2]); }],
    [/^已撤销 (\d+) 项(.*)$/, function (m) { return 'Undone ' + m[1] + ' item(s)' + translateSuffix(m[2]); }],
    [/^AI 整理完成：成功移动 (\d+) 项(.*)$/, function (m) { return 'AI organization done: moved ' + m[1] + ' item(s)' + translateSuffix(m[2]); }],
    [/^AI 重命名完成：成功 (\d+) 项(.*)$/, function (m) { return 'AI rename done: renamed ' + m[1] + ' item(s)' + translateSuffix(m[2]); }],
    [/^巡检新增 (\d+) 条异常，累计 (\d+) 条$/, function (m) { return 'Inspection found ' + m[1] + ' new issue(s), ' + m[2] + ' total'; }],
    [/^共 (\d+) 项$/, function (m) { return m[1] + ' item(s)'; }],
    [/^共 (\d+) 个文件(.*)$/, function (m) { return m[1] + ' file(s)' + translateSuffix(m[2]); }],
    [/^(左侧|右侧)已选中 (\d+) 项$/, function (m) { return (m[1] === '左侧' ? 'Left' : 'Right') + ': ' + m[2] + ' selected'; }],
    [/^请先连接(左侧|右侧)$/, function (m) { return 'Please connect ' + (m[1] === '左侧' ? 'Left' : 'Right') + ' first'; }],
    [/^请先连接(左侧|右侧)，再粘贴截图上传$/, function (m) { return 'Please connect ' + (m[1] === '左侧' ? 'Left' : 'Right') + ' before pasting a screenshot'; }],
    [/^请先连接(左侧|右侧)：(.+)$/, function (m) { return 'Please connect ' + (m[1] === '左侧' ? 'Left' : 'Right') + ': ' + m[2]; }],
    [/^检测到粘贴的图片，开始上传到(左侧|右侧)：(.+)$/, function (m) { return 'Pasted image detected; uploading to ' + (m[1] === '左侧' ? 'Left' : 'Right') + ': ' + m[2]; }],
    [/^正在上传，定时同步 (.+) 跳过本次$/, function (m) { return 'Uploading; scheduled sync ' + m[1] + ' skipped'; }],
    [/^(.+?) 已选中 (\d+) 项$/, function (m) { return m[1] + ': ' + m[2] + ' selected'; }],
    [/^(.+?) 的连接已失效且无法自动重连，请重新连接$/, function (m) { return m[1] + ' connection expired and could not reconnect automatically'; }],
    [/^已重命名为 (.+)$/, function (m) { return 'Renamed to ' + m[1]; }],
    [/^已加入书签：(.+)$/, function (m) { return 'Bookmarked: ' + m[1]; }],
    [/^已保存目录配对：(.+)$/, function (m) { return 'Saved directory pair: ' + m[1]; }],
    [/^已同时打开目录配对：(.+)$/, function (m) { return 'Opened directory pair: ' + m[1]; }],
    [/^已创建文件：(.+)$/, function (m) { return 'File created: ' + m[1]; }],
    [/^已创建目录：(.+)$/, function (m) { return 'Folder created: ' + m[1]; }],
    [/^已定位到目录并选中：(.+)$/, function (m) { return 'Located and selected: ' + m[1]; }],
    [/^已删除定时同步$/, function () { return 'Scheduled sync deleted'; }],
    [/^已删除收藏$/, function () { return 'Favorite deleted'; }],
    [/^已删除书签$/, function () { return 'Bookmark deleted'; }],
    [/^已提交镜像同步任务$/, function () { return 'Mirror sync task submitted'; }],
    [/^已提交传输$/, function () { return 'Transfer submitted'; }],
    [/^已重新提交传输$/, function () { return 'Transfer resubmitted'; }],
    [/^已同步$/, function () { return 'Synced'; }],
    [/^已复制到剪贴板$/, function () { return 'Copied to clipboard'; }],
    [/^操作成功$/, function () { return 'Operation succeeded'; }],
    [/^连接已断开$/, function () { return 'Connection lost'; }],
    [/^历史已清空$/, function () { return 'History cleared'; }],
    [/^审计记录已清空$/, function () { return 'Audit log cleared'; }],
    [/^共享剪贴板已清空$/, function () { return 'Shared clipboard cleared'; }],
    [/^已保存到共享剪贴板$/, function () { return 'Saved to shared clipboard'; }],
    [/^暂无回收或版本记录$/, function () { return 'No recycle or version records'; }],
    [/^目录时光机 · (.+)$/, function (m) { return 'Directory Time Machine · ' + m[1]; }],
    [/^已选 (\d+) \/ (\d+) 项$/, function (m) { return 'Selected ' + m[1] + ' / ' + m[2] + ' item(s)'; }],
    [/^共 (\d+) 项 · 已选 (\d+) 项$/, function (m) { return m[1] + ' item(s) · ' + m[2] + ' selected'; }],
    [/^发送选中项（(\d+)）$/, function (m) { return 'Send Selected (' + m[1] + ')'; }],
    [/^(左侧|右侧)（([AB])）$/, function (m) { return (m[1] === '左侧' ? 'Left' : 'Right') + ' (' + m[2] + ')'; }],
    [/^(左侧|右侧) 未连接 · (左侧|右侧) 未连接$/, function (m) { return (m[1] === '左侧' ? 'Left' : 'Right') + ' Not connected · ' + (m[3] === '左侧' ? 'Left' : 'Right') + ' Not connected'; }],
    [/^未连接 → 未连接$/, function () { return 'Not connected → Not connected'; }],
    [/^已应用$/, function () { return 'Applied'; }],
    [/^已取消传输$/, function () { return 'Transfer cancelled'; }],
    [/^尚无内容$/, function () { return 'No content'; }]
  ];

  function translateSuffix(s) {
    if (!s) return '';
    return s.replace(/，失败 (\d+) 项/g, ', $1 failed')
      .replace(/，(\d+) 个失败/g, ', $1 failed')
      .replace(/，(\d+) 项失败/g, ', $1 failed')
      .replace(/，剩余 (\d+) 项可再次撤销/g, ', $1 remaining')
      .replace(/ 项/g, ' item(s)')
      .replace(/ 个文件/g, ' file(s)');
  }

  function coreTranslate(core) {
    if (Object.prototype.hasOwnProperty.call(EN, core)) return EN[core];
    for (var i = 0; i < RULES.length; i++) {
      var mm = RULES[i][0].exec(core);
      if (mm) return RULES[i][1](mm);
    }
    return null;
  }

  function translateString(input) {
    if (typeof input !== 'string' || !HAS_CN.test(input)) return input;
    var m = input.match(/^(\s*)([\s\S]*?)(\s*)$/);
    if (!m) return input;
    var out = coreTranslate(m[2]);
    if (out == null || HAS_CN.test(out)) return input;
    return m[1] + out + m[3];
  }

  var lang = 'zh';
  try {
    var saved = localStorage.getItem(STORAGE_KEY);
    if (saved === 'en') lang = 'en';
  } catch (e) { /* ignore */ }

  var origText = new WeakMap();
  var origAttr = new WeakMap();

  function skipped(el) {
    return !!(el && el.closest && el.closest(SKIP_SEL));
  }

  function translateTextNode(node) {
    var v = node.nodeValue;
    if (!v || !HAS_CN.test(v)) return;
    var out = translateString(v);
    if (out === v) return;
    origText.set(node, v);
    node.nodeValue = out;
  }

  function translateAttr(el, attr) {
    if (!el || !el.getAttribute) return;
    var v = el.getAttribute(attr);
    if (!v || !HAS_CN.test(v)) return;
    var out = translateString(v);
    if (out === v) return;
    var store = origAttr.get(el);
    if (!store) { store = {}; origAttr.set(el, store); }
    store[attr] = v;
    el.setAttribute(attr, out);
  }

  function applySubtree(root) {
    if (!root) return;
    if (root.nodeType === 3) {
      if (!skipped(root.parentNode)) translateTextNode(root);
      return;
    }
    if (root.nodeType !== 1 && root.nodeType !== 9) return;
    if (root.nodeType === 1) {
      if (skipped(root)) return;
      for (var a = 0; a < ATTRS.length; a++) translateAttr(root, ATTRS[a]);
    }
    var walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
      acceptNode: function (n) {
        if (!n.nodeValue || !HAS_CN.test(n.nodeValue)) return NodeFilter.FILTER_REJECT;
        if (skipped(n.parentNode)) return NodeFilter.FILTER_REJECT;
        return NodeFilter.FILTER_ACCEPT;
      }
    });
    var n;
    while ((n = walker.nextNode())) translateTextNode(n);
    if (root.nodeType === 9) root = root.documentElement;
    var els = root.querySelectorAll ? root.querySelectorAll('*') : [];
    for (var i = 0; i < els.length; i++) {
      if (skipped(els[i])) continue;
      for (var j = 0; j < ATTRS.length; j++) translateAttr(els[i], ATTRS[j]);
    }
  }

  function restoreAll(root) {
    if (!root) return;
    var walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, null);
    var n;
    while ((n = walker.nextNode())) {
      if (origText.has(n)) {
        n.nodeValue = origText.get(n);
        origText.delete(n);
      }
    }
    var els = root.querySelectorAll ? root.querySelectorAll('*') : [];
    for (var i = 0; i < els.length; i++) {
      var store = origAttr.get(els[i]);
      if (!store) continue;
      for (var k in store) {
        if (Object.prototype.hasOwnProperty.call(store, k)) els[i].setAttribute(k, store[k]);
      }
      origAttr.delete(els[i]);
    }
    if (origAttr.has(root)) {
      var st = origAttr.get(root);
      for (var kk in st) {
        if (Object.prototype.hasOwnProperty.call(st, kk)) root.setAttribute(kk, st[kk]);
      }
      origAttr.delete(root);
    }
  }

  var observer = new MutationObserver(function (list) {
    if (lang !== 'en') return;
    for (var i = 0; i < list.length; i++) {
      var m = list[i];
      if (m.type === 'childList') {
        for (var j = 0; j < m.addedNodes.length; j++) applySubtree(m.addedNodes[j]);
      } else if (m.type === 'characterData') {
        if (!skipped(m.target.parentNode)) translateTextNode(m.target);
      } else if (m.type === 'attributes') {
        if (!skipped(m.target)) translateAttr(m.target, m.attributeName);
      }
    }
  });
  observer.observe(document.documentElement, {
    subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ATTRS
  });

  var btn = null;
  function updateButton() {
    if (!btn) return;
    btn.textContent = lang === 'zh' ? 'EN' : '中文';
    btn.title = lang === 'zh' ? 'Switch to English' : '切换为中文';
  }
  function setLang(next) {
    next = next === 'en' ? 'en' : 'zh';
    if (next === lang) return;
    if (next === 'zh') {
      restoreAll(document.documentElement);
    }
    lang = next;
    try { localStorage.setItem(STORAGE_KEY, lang); } catch (e) { /* ignore */ }
    document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
    updateButton();
    if (lang === 'en') applySubtree(document.documentElement);
    try { window.dispatchEvent(new CustomEvent('fb-lang-change', { detail: { lang: lang } })); } catch (e) { /* ignore */ }
  }

  function mountButton() {
    if (btn || !document.querySelector('.topbar')) return;
    btn = document.createElement('button');
    btn.id = 'btnLang';
    btn.type = 'button';
    btn.className = 'btn lang-btn';
    btn.setAttribute('data-no-i18n', '1');
    btn.addEventListener('click', function () { setLang(lang === 'zh' ? 'en' : 'zh'); });
    document.querySelector('.topbar').appendChild(btn);
    updateButton();
  }

  // 原生确认/提示框也做翻译
  var nativeConfirm = window.confirm, nativeAlert = window.alert, nativePrompt = window.prompt;
  window.confirm = function (msg) { return nativeConfirm.call(window, lang === 'en' ? translateString(String(msg)) : msg); };
  window.alert = function (msg) { return nativeAlert.call(window, lang === 'en' ? translateString(String(msg)) : msg); };
  window.prompt = function (msg, def) { return nativePrompt.call(window, lang === 'en' ? translateString(String(msg)) : msg, def); };

  window.I18N = {
    t: translateString,
    setLang: setLang,
    get lang() { return lang; }
  };

  document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
  mountButton();
  if (lang === 'en') applySubtree(document.documentElement);
})();
