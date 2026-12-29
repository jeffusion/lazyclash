# Linux 系统代理设计

用户操作的对象是当前桌面的系统代理。开关回答「桌面是否指向本实例」，自动同步回答「本实例能否再次写入」。两个判断独立。lazyclash 的 TUI 可以随时退出，内核也可能从 SSH 启停，桌面侧不需要常驻进程。操作说明和验收方法见[系统代理](desktop-proxy.md)。

## 比较过的路线

| 路线 | 适用场景 | 取舍 |
| --- | --- | --- |
| Python 辅助程序调用 GIO、Qt | 能统一打包解释器、PyGObject 和匹配 Qt 版本的绑定 | 原生语义完整，发行时需要额外组件和启动子进程 |
| 现成 sysproxy 库或直接运行桌面命令 | 命令齐全、只需要简单启停的环境 | 实现较短。逐键写入会暴露中间状态，读取有效值无法单独判断是否存在[用户覆盖](https://docs.gtk.org/gio/method.Settings.get_user_value.html) |
| CGO 或动态加载原生库 | 已经链接 GTK 或 Qt 的桌面程序 | 能交给桌面库处理格式。CGO 不符合单文件构建约束，[`purego` 在 Linux 上的动态加载入口](https://github.com/ebitengine/purego/blob/3285936baefd47c19d8189973c7cb0349c6a77e4/dlfcn_nocgo_linux.go)仍需动态库 |
| **纯 Go 读取必要字段，通过桌面服务或文件原子提交** | 当前采用。命令行和 TUI 都可以短时运行 | `CGO_ENABLED=0`，单文件。需要维护受限的二进制格式读取、文件锁和 dconf 写入协议，未知格式拒写 |

[桌面门户的 ProxyResolver](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.ProxyResolver.html)可以查询 URI 使用的代理，缺少配置写入接口。D-Bus 认证、消息编解码和连接管理使用 [godbus/dbus v5.2.4](https://github.com/godbus/dbus/tree/v5.2.4)，其[模块](https://github.com/godbus/dbus/blob/v5.2.4/go.mod)依赖与现有 Go 和 `x/sys` 版本兼容。评估过的 [gvariant-go](https://github.com/qiuzhiqian/gvariant-go/blob/5c47ed4eaa0bd45ee6c711b7d9e4fc89a512baed/README.md)支持更多类型，但部分异常值可能被解释为默认值，还需要另外处理 GVDB 索引、策略与写入。这里把格式范围限制在代理 schema。

## 客户端行为对比

| 项目 | 可借鉴的行为 | 适用边界 |
| --- | --- | --- |
| [Clash Verge Rev 的开关](https://github.com/clash-verge-rev/clash-verge-rev/blob/92a65dbb3833f583a7c47f7c0773cbeffa8baa6c/src/hooks/use-system-proxy-state.ts#L33-L44) | 手动模式要求系统代理启用且服务地址等于当前主机和混合端口。PAC 模式匹配自身脚本地址 | 适合持续运行的图形客户端，提供[可选代理守护](https://github.com/clash-verge-rev/clash-verge-rev/blob/92a65dbb3833f583a7c47f7c0773cbeffa8baa6c/src-tauri/src/core/sysopt.rs)。lazyclash 只发布手动模式，不持续纠偏 |
| [Clash Verge Rev 的依赖版本](https://github.com/clash-verge-rev/clash-verge-rev/blob/92a65dbb3833f583a7c47f7c0773cbeffa8baa6c/src-tauri/Cargo.toml#L74)和 [sysproxy-rs 0.7.3](https://github.com/clash-verge-rev/sysproxy-rs/blob/995ad8130bc6b9c5afb6ee46196dc60111baae76/src/linux.rs) | KDE 关闭写 `ProxyType=0`，支持多种桌面命令 | 相比[上游 sysproxy-rs](https://github.com/zzzgydi/sysproxy-rs/blob/4d4ed19800385bad3e1d4174ff3ac33acc2fcf1d/src/linux.rs)，该分支还会尝试补写 GTK 或 dconf。lazyclash 只操作当前桌面的一个后端 |
| [sysproxy-go 的 Linux 实现](https://github.com/UruhaLushia/sysproxy-go/blob/24a6e2f3d17a4585317060867b74178a92e9502c/sysproxy/sysproxy_linux.go) | 处理多个桌面标识，区分 Plasma 命令版本，关闭写 0 并通知 KIO | 适合能提供桌面工具的 Go 程序。名称映射到 GNOME 不保证当前应用遵循其配置 |
| [FlClash](https://github.com/chen08209/FlClash/blob/3bd22c49e67c1ae805a6278d102bd317435ad844/plugins/native/rust/src/proxy/linux.rs) | KDE 先写地址和例外，最后启用模式。关闭写 0 并通知 KIO | 分步执行可以缩短中间状态的持续时间，仍可能部分失败 |
| [sing-box](https://github.com/SagerNet/sing-box/blob/1914b7044e237153661c19205a4f9f9fc525354d/common/settings/proxy_linux.go) | 根据可用命令选择路径，KDE 关闭写 0 | 可服务于需要从提权进程切回用户的部署。lazyclash 的系统实例与用户实例相互独立 |

## 组件和调用边界

- `internal/proxy/sysproxy` 只依赖账号、桌面、通用绕过规则和私有文件操作。`Inspect` 读取状态，`Set` 执行明确操作，`Reconcile` 仅同步本实例未被改动的设置。后两者共用写入、核验和失败处理。组件无需知道内核、订阅、界面或服务名。
- `internal/app` 负责验证 Mihomo 实例、混合端口、访问策略和匿名 SOCKS5 握手。快照复用终端代理已完成的本机握手。带认证的终端端点不能直接给桌面使用。关闭只需要桌面互斥锁。
- 可读的手动模式下，非空的代理目标必须指向同一可识别的本机地址和当前混合端口，开关才显示开启。多个不同的地址在详情中分项展示。实际端口优先，监听暂不可用时仍可按已知配置判断地址和执行关闭。
- TUI 在启动、显式刷新、已有状态变化及从其他窗口切回概览或设置页时复用状态快照。慢设备按已测得的本地核验耗时适配刷新超时。没有另设轮询或保活。`status --json` 保留 `Desktop`、`State`、`Detail`、`Port`、`CanEnable` 和 `CanDisable`。其他代理启用时可以同时允许开启和关闭，实际主机、PAC 地址、凭据和例外列表不加入 JSON。

## 会话与权限

检查实际 UID、有效 UID、登录环境、本地显示套接字和用户总线。优先向系统 logind 查询调用进程。[用户管理器拉起的进程可能不属于登录会话](https://www.freedesktop.org/software/systemd/man/latest/sd_pid_get_session.html)，此时普通账号必须只有一个合格的活动图形登录。没有登录管理器时，额外要求本机桌面 Shell 的总线证据。logind 明确拒绝时不会退回环境变量。直接登录桌面的 root 仅可操作自己的配置。

按 `XDG_CURRENT_DESKTOP` 的有序标识、登录记录、会话环境和桌面服务识别后端。使用同一 GNOME schema 的桌面共享实现。KDE、DDE 和 GNOME 后端相互冲突时拒写。会话总线上有桌面 Shell 时还需核对桌面标识。Budgie、Unity 和 Pantheon 使用 `org.gnome.Shell` 兼容名称时，分别查询两个名称的进程 ID，拒绝名称丢失、归属不同或会话标识冲突的写入。等待跨实例锁期间登录可能改变，实际写入前再次核实会话。桌面配置及私有文件检查所有者、访问权限、链接和 ACL。只读文件不能通过目录替换绕过。

## 自动同步与中断

在用户配置目录的 `lazyclash/sysproxy` 下以同一把锁串行化各实例。按实际配置库区分 `kioslaverc.active` 和 `gnome.active`，共享 dconf 用户库的桌面也共享同一记录。无记录的普通状态查询不创建目录。旧格式不会赋予权限，也无需转换。

- 记录权限为 `0600`。写入前检查私有目录的默认 ACL，避免生成下次无法安全读取的记录。保存明确关闭模式、需要恢复的其他字段及其用户覆盖标记、实例标识、端口和自定义例外。对照桌面时重新构造目标。替换或关闭尚未核验时才需要上一个目标。任何已有 PAC 地址、认证用户名和密码都不写入记录。
- 每次观察都比较完整的写入字段及用户覆盖标记。只有匹配的实例可以自动改端口、同步例外或停机清理。观察到其他设置后立即撤销权限，包括旧地址随后又出现的情况。地址相同本身不创建记录。手动关闭其他代理只改模式。
- 正常关闭把模式设为关闭，其他字段按原有用户值写回或撤销临时覆盖。新生效的继承值可能与开启前不同。保持原例外顺序和重复项，仅对新增例外建立索引。KDE 反向例外表示要代理的目标，开启时不能当作绕过项合并。
- 调用前后各自完全相同的更改、两次观察之间发生又被撤回的修改，无法仅靠快照识别。绕过文件锁的编辑器或外部 dconf 写入者也可能在最后一次比较与实际提交之间写入。遇到冲突不得用旧快照覆盖新结果。

| 发生的情况 | 处理方式 |
| --- | --- |
| 写入前确定失败 | 保留原桌面配置，撤回本次预备记录。已发现外部编辑时同时撤销旧权限 |
| 进程在切换时退出 | 下次读取仅保留与桌面完全一致的一方。都不匹配时放弃自动操作 |
| 关闭中断 | 如果原目标仍完整匹配，本实例下次同步继续关闭。若已关闭则清除记录 |
| 提交结果不确定或读回不一致 | 核验实际设置，无法读取时保留可供下次核对的信息。明确不一致就撤销权限，不盲目重写 |
| KDE 通知失败 | 已保存的设置保持有效，提示重开受影响应用。不会重复广播 |
| 内核修改成功但桌面同步失败 | 说明桌面错误，保留已提交的内核变更 |

### 混合端口热更新

Mihomo 先切换监听，lazyclash 核验新旧套接字归属、控制器回读和就绪状态，提交配置代后再同步桌面。旧配置代的清理放在端点发布之后，仍在同一次实例锁内完成。两次发布之间，应用仍可能尝试已关闭的旧端口。空闲的 KIO 工作进程还可能在下一条请求开始后才处理配置变更。

systemd 的单次查询同时取得加载的单元定义和进程身份，查询前后检查磁盘上的定义。就绪检查只在首次尝试复用刚核实的进程。配置切换前后仍独立检查进程身份。

用户实例在同一次持锁操作内确认安装文件、运行中的可执行文件和已计算摘要的文件一致，且刚提交的配置代未变时，可以省去一次完整安装读取。无法确认可执行文件身份时走完整校验。发布前仍核对服务、控制套接字对端、实际混合端口、实时访问规则及匿名 SOCKS5 握手。跨实例互斥、写前会话与外部编辑检查、写后核验和单次 KIO 通知保持不变。

## 后端维护范围

**GSettings**　通过 [GVDB v0 索引](https://github.com/GNOME/gvdb/blob/93b9891602b0428e1303ba6e94b46de6a11314f8/gvdb/gvdb-format.h)按名称查找已编译的 [schema](https://github.com/GNOME/gsettings-desktop-schemas/blob/4b10327f13edc06b7982f8c865375f6fde013ef0/schemas/org.gnome.system.proxy.gschema.xml.in)、系统默认值、管理员锁和用户值。只读必要键，限制单个数据块为 4 MiB，不转储数据库，也不读取认证用户名和密码。写入时只编码字符串、字符串数组、布尔和端口所需的 GVariant 类型。使用 [dconf 的 `a{smv}` 变更集](https://github.com/GNOME/dconf/blob/264e6598863fc1d9ad6edb4c58d86f82ea669927/common/dconf-changeset.c#L617)交给用户写入服务，由服务发布并通知客户端。dconf 数据库从不由 lazyclash 直接改写。

读状态不启动写入服务。实际写入时，[服务自行解析配置目录](https://github.com/GNOME/dconf/blob/264e6598863fc1d9ad6edb4c58d86f82ea669927/service/dconf-writer.c#L327-L331)。只检查终端环境会漏掉写入另一份数据库的情况。通过 [D-Bus 连接凭据](https://dbus.freedesktop.org/doc/dbus-specification.html#bus-messages-get-connection-credentials)确认写入服务的 UID 和 PID 后，读取该进程的 [`/proc` 初始环境](https://docs.kernel.org/filesystems/proc.html)，仅提取 `HOME` 和 `XDG_CONFIG_HOME`，随后清空读取缓冲。不记录环境内容。再核对服务和调用端看到的配置目录、dconf 目录及现有数据库是否为同一文件系统对象。把提交限定在已检查的唯一总线连接上，避免服务重启后写到另一个进程。无法核实就拒写。

这些格式属于上游实现细节。新格式、新的 [profile 类型](https://github.com/GNOME/dconf/blob/264e6598863fc1d9ad6edb4c58d86f82ea669927/engine/dconf-engine-profile.c)或不一致的写入路径都需要重新验证。回归依据包括由 GLib 独立生成的字节样本、真实编译的策略库、隔离的 dconf 写入服务和桌面中持续运行的客户端。底层没有原子的条件写入，最后比较和提交之间仍可能有并发改动。

**Plasma**　对每份文件限制为 1 MiB，按配置优先级合并 `kioslaverc`，只改 `[Proxy Settings]` 下的七个键。使用兼容 [KConfig](https://github.com/KDE/kconfig/blob/80c6aab416c12a707ed5965bdaa5514c6114dbce/src/core/kconfiginibackendreader_p.h) 的 [Qt 文件锁](https://github.com/qt/qtbase/blob/6.8/src/corelib/io/qlockfile_unix.cpp)，重新核对各层文件后同目录原子发布。按 [KConfig 的解析规则](https://github.com/KDE/kconfig/blob/80c6aab416c12a707ed5965bdaa5514c6114dbce/src/core/kconfigini.cpp#L104-L154)处理空白和整文件锁。无法无损解释的键修饰、重复字段或锁定项都会阻止写入。原文件的权限和具有读取权限的组在替换时保留。配置提交后发送 [KIO 重载信号](https://github.com/KDE/kio-extras/blob/b9b00e8d0d528c0034c70a99826cd7a7eeea3bd6/kcms/proxy/ksaveioconfig.cpp)。不遵守 Qt 锁的写入者仍可能与最后一次发布竞争。[Qt、KIO 和 libproxy](https://github.com/KDE/kio-extras/blob/b9b00e8d0d528c0034c70a99826cd7a7eeea3bd6/kcms/proxy/README.md)的读取与缓存行为各异，配置读回与客户端流量需要分开验收。

[libproxy 0.4.18](https://github.com/libproxy/libproxy/blob/0.4.18/libproxy/modules/config_kde.cpp)按整秒比较修改时间。同一秒连续替换时，临时文件在发布前会设置与上一版不同的秒值。无需等待或再次写入。

[libproxy 0.5.9 的 KDE 插件](https://github.com/libproxy/libproxy/blob/0.5.9/src/backend/plugins/config-kde/config-kde.c#L93-L159)在首次打开文件失败时不会注册监听。重新读取时缺少 `ProxyType` 也可能沿用缓存。正常关闭始终保留显式的 0。首次创建配置之前已经运行的应用可能需要重开，一次 KIO 通知无法保证所有应用都更新。
