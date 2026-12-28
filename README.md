# SnapTranslate

<p align="center">
  <strong>免费、轻量、开箱即用的 Windows 桌面截图与原位翻译工具</strong><br/>
  Pure Go (零 CGO) · MyGo (WebView2) · Vue 3 · TypeScript · GSAP
</p>

<p align="center">
  <img alt="Platform" src="https://img.shields.io/badge/Platform-Windows%2010%2F11%20(x64)-0078D4?style=flat-square" />
  <img alt="Go" src="https://img.shields.io/badge/Go-Pure%20Go%20(No%20CGO)-00ADD8?style=flat-square" />
  <img alt="Frontend" src="https://img.shields.io/badge/Frontend-Vue%203%20%2B%20TS%20%2B%20GSAP-42b883?style=flat-square" />
  <img alt="License" src="https://img.shields.io/badge/License-MIT-black?style=flat-square" />
</p>

**SnapTranslate** 是一款面向 Windows 平台的免费开源桌面截图翻译软件，集 **常规区域截图标注**、**截图 OCR 原位覆写翻译**、**多窗口置顶贴图** 与 **AI 视觉/文本大模型增强** 于一体。默认内置 **纯 Go 直调 ONNX Runtime + 百度 PP-OCRv6（50 语种）离线识别引擎** 与 **Bing 国内直连免费翻译**，零配置开箱即用，提供单文件图形化安装/卸载向导。

---

## 核心功能

### 1. 常规截图与完整标注 (`Alt+A`)
- **物理分辨率零偏移抓屏**：纯 Go 调用 Win32 GDI 抓取显示器真实物理像素，完美适配 125% / 150% / 200% 等高 DPI 缩放屏。
- **像素级放大镜与取色**：实时显示光标坐标、像素网格放大镜与 HEX 色值，按 `C` 键一键复制颜色。
- **智能窗体识别与 8 方向微调**：截屏瞬间调用 Win32 `EnumWindows` + DWM 边界自动识别可见窗口，鼠标滑过即高亮，**单击选中窗口、拖拽自由框选**；支持 8 方向手柄微调尺寸，预热无边框覆盖层实现零闪烁瞬时呼出。
- **全套标注工具**：矩形、椭圆、箭头、自由画笔、荧光笔高亮、真实像素化马赛克打码、文字标注，支持颜色/线宽切换以及撤销/重做（`Ctrl+Z` / `Ctrl+Y`）。
- **快捷导出**：`Enter` 或 `Ctrl+C` 一键复制到剪贴板并关闭，支持另存 PNG、`P` 键直接贴图、`T` 键直接原位翻译、`Esc` 或右键取消。

### 2. 截图 OCR 与原位覆写翻译 (`Alt+T`)
- **三模式 OCR 识别引擎 + Umi-OCR 排版合并**：
  - **PP-OCRv6 离线引擎（默认，纯 Go 直调 ONNX）**：零 CGO、零外部子进程，纯 Go 通过 `syscall.LazyDLL` 直调微软 `onnxruntime.dll` 推理百度最新 **PP-OCRv6_small**（50 语种统一模型，18,708 字符官方字典），内置 DBNet 检测与桌面小图标防粘连校准 + 纯 Go 移植的 **Umi-OCR v2 `tbpu` 段落/代码合并算法**（同栏投影判断、首行缩进、中日韩/西文空格智能拼接、短菜单项保护），热推理 ~300 ms，安装即开箱可用。
  - **Windows 系统离线 OCR（轻量备选）**：后台常驻隐藏 WinRT OCR Worker，毫秒响应、极低内存占用；同样享受 Umi-OCR `tbpu` 段落合并与小图标噪点过滤。
  - **AI 视觉大模型 OCR（可选）**：按需展开独立视觉 API 配置（预置智谱 `glm-4v-flash`、硅基流动 `Qwen2.5-VL`、OpenAI `gpt-4o-mini`、本地 Ollama `qwen2.5vl:7b`），支持 **两段式精译**（视觉模型高准确识字 → 任意下游翻译引擎）或一键切换 **视觉一步直译**。
- **多引擎免费免 Key 翻译 + 自动容灾**：
  - 内置 **Bing 免费翻译（默认，国内直连、原生 1:1 批量映射）**、**有道免费翻译**、**Google 免费翻译**、**MyMemory 免费翻译**，主引擎异常时自动切换兜底。
  - 支持智能中英互译及多语种互译，也支持在设置中按需展开 **自定义 OpenAI 兼容大模型**（OpenAI / DeepSeek / SiliconFlow / 本地 Ollama 等）。
- **3× 高清原位覆写渲染**：自动采样文字框周边背景色与高对比文字色，直接在原图文字区域覆写译文，输出高分屏清晰的译文图。
- **双语对照工作台**：
  - 支持「原位覆写译文 / 原始截图 / 左右对比」三种视图切换；独立裁切双视口支持同步滚轮缩放、拖拽平移与锐化清晰显示，放大绝不重叠。
  - 支持 GSAP `Flip` 平滑折叠下方文本区以扩大图片视口；支持编辑 OCR 原文后即时重译、一键 AI 看图精译、`Ctrl+V` 粘贴图片或拖拽本地图片翻译，以及单条/全部历史记录管理。

### 3. 屏幕置顶贴图悬浮窗 (`Alt+S` / `Alt+P`)
- **外部独立工具栏**：36px 顶部操作栏独立于图片正上方，绝不遮挡图片任何像素。
- **多贴图并发置顶**：支持同时在屏幕顶层钉住多张截图或译文，自由拖拽、滚轮等比缩放、`Ctrl+滚轮` 调节窗口透明度。
- **全键盘效率操作**：`1` 原图、`2` 原位译文、`3` 双语文字、`T` 即时翻译/切换、`Ctrl+C` 复制、`Ctrl+S` 保存、`Esc` 关闭。

### 4. 现代桌面体验与一键分发
- **日出/日落主题切换与细腻动效**：采用极简黑曜石高对比配色与自定义 1.75px 线性 SVG 图标，结合 GSAP 弹性导航、分段滑块、开关动效及自适应按钮水波纹；完整支持简体中文 / English 双语实时同步。
- **首次启动漫游式引导**：初次安装打开即弹出 GSAP 聚光灯交互式 7 步功能导览（兼容开机静默自启，仅在首次显示主窗体时展示），并支持在「设置 → 新手漫游引导」中随时重新打开。
- **系统托盘与开机静默自启**：关闭主窗口自动最小化到托盘常驻，可在设置中一键开启 Windows 开机自启（`--autostart` 静默驻留托盘不弹窗）。
- **单文件图形化安装/卸载向导**：无需安装 NSIS 或解压压缩包，发送单个 `SnapTranslate-Setup-1.2.0.exe`（已完整内嵌 PP-OCRv6 离线模型与 ONNX Runtime）即可一键安装至 `%LocalAppData%\SnapTranslate`（免管理员 UAC 弹窗），自动创建桌面与开始菜单快捷方式，并支持在 Windows「应用和功能」中一键干净卸载。

---

## 系统架构

### 整体架构图

```mermaid
flowchart TB
    subgraph UI["前端视图层 Vue 3 + TypeScript + GSAP"]
        Main["MainStudio.vue - 工作台 / 历史 / 设置"]
        Overlay["OverlayView.vue - 预热截屏与标注层"]
        Pin["PinView.vue - 多实例置顶贴图窗"]
        Render["inplaceRenderer.ts - 3x 原位覆写渲染"]
        Pipe["ocrPipeline.ts - 统一 OCR 与翻译调度"]
    end

    subgraph Bridge["MyGo 类型安全 IPC 桥接层 零 CGO"]
        RPC["TS Bindings - src/mygo.ts"]
        Events["后端事件推送 - capture / record / notice"]
    end

    subgraph Core["Go 核心服务层 internal/app"]
        Service["Service 编排中心 - 多窗口 / 热键 / 托盘 / 历史"]
    end

    subgraph Modules["纯 Go 系统与能力模块 internal"]
        Cap["capture - Win32 GDI 物理抓屏与取色"]
        Clip["clipboard - Win32 剪贴板图片与文本"]
        OCR["ocr - 纯 Go ONNX PP-OCRv6 / WinRT / tbpu"]
        Trans["translate - Bing / 有道 / Google / MyMemory / LLM / Vision"]
        Cfg["config - AppData 配置持久化"]
        Auto["autostart - HKCU 注册表静默自启"]
    end

    Main --> Pipe
    Overlay --> Pipe
    Pin --> Pipe
    Main --> Render
    Pin --> Render
    Pipe --> RPC
    RPC --> Service
    Service --> Events
    Events --> Main
    Events --> Overlay
    Service --> Cap
    Service --> Clip
    Service --> OCR
    Service --> Trans
    Service --> Cfg
    Service --> Auto
```

### 截图翻译数据流

```mermaid
flowchart LR
    A["全局快捷键 Alt+T"] --> B["Win32 GDI 物理抓屏"]
    B --> C["预热 Overlay 选区裁剪"]
    C --> D{"选择 OCR 引擎"}
    D -->|PP-OCRv6 默认| E1["纯 Go ONNX DBNet+CTC + tbpu 段落合并"]
    D -->|Windows 离线 OCR| E2["2x 放大与留白 + WinRT + tbpu"]
    D -->|AI 视觉两段式| F["Vision LLM 纯文本转写"]
    D -->|AI 视觉一步直译| G["Vision LLM 图像直译"]
    E1 --> H["选定翻译引擎 Bing / 有道 / Google / LLM"]
    E2 --> H
    F --> H
    H --> I["边界采样 + 3x 原位覆写渲染"]
    G --> I
```

### 目录结构

```text
snap-translate/
├── main.go                          # 应用入口：窗口编排、事件通道、系统托盘、--autostart 处理
├── mygo.config.ts                   # MyGo 构建与应用元数据配置
├── assets/icon.png                  # 应用主图标
├── internal/
│   ├── app/
│   │   ├── service.go               # 核心业务 Service（截图、OCR/翻译编排、多贴图管理、热键）
│   │   ├── icon.go                  # 内嵌托盘图标资源 (go:embed)
│   │   └── pipeline_test.go         # 截屏、OCR、颜色采样与免费翻译端到端测试
│   ├── capture/capture_windows.go   # 纯 Go Win32 GDI 多屏物理抓屏、光标定位与边框采样
│   ├── clipboard/clipboard_windows.go # 纯 Go Win32 剪贴板图片/文本读写
│   ├── ocr/
│   │   ├── ort_windows.go           # 纯 Go (零 CGO) 微软 ONNX Runtime C-API 驱动
│   │   ├── ppocrv6_windows.go       # 百度 PP-OCRv6 DBNet 检测 + CTC 识别引擎
│   │   ├── tbpu.go                  # 纯 Go 移植 Umi-OCR v2 段落/行合并算法
│   │   └── ocr_windows.go           # 常驻隐藏 WinRT OCR 引擎与图像预处理
│   ├── translate/translate.go       # Bing/有道/Google/MyMemory/OpenAI 文本及视觉大模型客户端
│   ├── config/config.go             # 配置模型与持久化存储
│   └── autostart/autostart_windows.go # Windows 开机自启注册表管理
├── cmd/setup/                       # 零依赖独立图形安装/卸载向导（内嵌 gzip 压缩主程序）
│   ├── main.go
│   ├── setup_windows.go             # 解压部署、快捷方式、卸载注册表与自清理卸载逻辑
│   └── ui/index.html                # 安装/卸载向导前端界面
├── scripts/
│   ├── mygo-run.mjs                 # 自动注入 GOFLAGS=-buildvcs=false 运行 MyGo
│   └── build-setup.mjs              # 一键构建主程序 → gzip 压缩 → 编译单文件安装器
└── src/
    ├── views/
    │   ├── MainStudio.vue           # 主工作台（翻译、历史、按需展开设置页）
    │   ├── OverlayView.vue          # 全屏截图、放大镜取色与标注层
    │   └── PinView.vue              # 外部独立顶栏悬浮贴图窗口
    ├── components/                  # AppIcon、SegmentedSwitch、ToggleSwitch、ThemeSkyTransition
    ├── utils/                       # inplaceRenderer、ocrPipeline、languages、ripple
    └── i18n/index.ts                # 简体中文 / English 国际化词条
```

---

## 启动与使用方式

### 方式一：普通用户直接安装使用（推荐）

前往本仓库的 **[Releases](../../releases)** 页面下载单文件安装程序 **`SnapTranslate-Setup-1.2.0.exe`**（~45 MB，已内置 PP-OCRv6 50 语种离线模型与 ONNX Runtime）：

- 双击即可打开图形化安装向导，一键安装至 `%LocalAppData%\SnapTranslate`，**无需管理员 UAC 权限**。
- 自动创建桌面与开始菜单快捷方式，安装时可按需勾选「开机自启（静默驻留托盘）」。
- 如需卸载，直接在 Windows「设置 → 应用」中点击卸载，即可干净移除程序、快捷方式与自启项。

> **运行前提**：Windows 10 / 11 (64-bit)，系统内置或已安装 Microsoft Edge WebView2 Runtime（Windows 11 默认自带）。

### 方式二：源码本地开发与构建

#### 环境要求
- **OS**：Windows 10 / 11 (x64)
- **Go**：1.24+（`go.mod` 会自动管理所需工具链，纯 Go 无需安装 GCC / MinGW）
- **Node.js**：20+ 与 **pnpm**

#### 常用命令

```powershell
# 1. 安装前端依赖
pnpm install

# 2. 启动开发模式（Go 后端 + Vite 热更新前端）
pnpm dev

# 3. 同步 Go -> TypeScript 绑定文件 (src/mygo.ts)
pnpm run generate

# 4. 运行类型校验与 Go 单元测试
pnpm run typecheck
$env:GOFLAGS="-buildvcs=false"; go test -v ./internal/...

# 5. 编译单文件便携版（输出 build/windows-amd64/SnapTranslate.exe）
pnpm run build

# 6. 一键打包单文件图形安装/卸载向导（输出 build/SnapTranslate-Setup-1.2.0.exe）
pnpm run build:setup
```

### 默认快捷键速查

| 场景 | 快捷键 | 功能 |
| :--- | :--- | :--- |
| **全局** | `Alt+A` | 区域截图与标注编辑 |
| **全局** | `Alt+T` | 区域截图并翻译 |
| **全局** | `Alt+S` | 区域截图并置顶贴图 |
| **全局** | `Alt+P` | 剪贴板图片置顶贴图 |
| **截图选区** | `C` / `P` / `T` | 复制像素色值 / 选区贴图 / 选区原位翻译 |
| **截图选区** | `Enter` / `Ctrl+C` | 复制截图并关闭选区 |
| **悬浮贴图** | `1` / `2` / `3` / `T` | 切换原图 / 原位译文 / 双语 / 触发翻译 |
| **悬浮贴图** | `滚轮` / `Ctrl+滚轮` | 等比缩放贴图 / 调节窗口透明度 |

---

## 核心优势

1. **纯 Go 零 CGO、内置高精 PP-OCRv6 离线识字**
   - 基于纯 Go（零 CGO）与系统原生 WebView2，不捆绑 Chromium 内核；同时通过纯 Go 直调 `onnxruntime.dll` 内嵌百度最新 **PP-OCRv6**（50 语种）+ Umi-OCR `tbpu` 段落排版算法，无需子进程 IPC 开销，冷启动迅速、中英混排与代码识别极准。
2. **真免费、开箱即用、国内直连稳定**
   - 默认采用 **PP-OCRv6 离线识字 + Bing 免费翻译**，零 API Key、零注册、中国大陆免代理直连；同时内置 Windows OCR 备选与有道、Google、MyMemory 自动容灾切换，彻底告别「打不开 / 额度用尽」的尴尬。
3. **高阶 AI 能力按需扩展，灵活解耦**
   - 日常免费引擎清爽无干扰；当需要识别复杂排版、手写体或专业术语时，可随时切换 **AI 视觉大模型 OCR**（支持「视觉精准识字 + 免费翻译」或「视觉一步直译」）以及 **OpenAI 兼容文本大模型**，配置抽屉按需平滑展开。
4. **面向高分屏与高频工作流的细节打磨**
   - 物理像素抓屏零偏移、预热截屏窗口零闪烁、3× 超清原位覆写文字锐利、独立双视口缩放防堆叠、贴图顶栏外置零遮挡，真正达到主力生产力工具水准。
5. **分享零门槛，安装卸载一体化**
   - 自研纯 Go 图形化安装/卸载向导将主程序 gzip 内嵌为单个 `.exe`，发给不懂技术的同事或朋友也能双击即装、无 UAC 拦截、一键干净卸载。

---

## 开源协议

本项目基于 [MIT License](./LICENSE) 开源，欢迎 Star、Issue 与 Pull Request。
