# Linux 系统代理的实现选择

lazyclash 的 TUI 可以随时退出，Mihomo 也可以从 SSH 管理。桌面设置属于登录账号，并且可能由多个会话共享。因此每次操作只处理一个已确认的本地桌面后端，按需核对，允许用户随后在控制中心自行修改。使用说明、限制和测试步骤见[系统代理](desktop-proxy.md)。

## 比较过的路线

| 路线 | 适用场景及优点 | 对 lazyclash 的代价 |
| --- | --- | --- |
| 沿用 Python 辅助程序，通过 GIO 与 Qt 调原生接口 | 桌面套件能打包解释器和对应版本的绑定时，能直接复用原生配置语义 | 需要 PyGObject 和匹配 Qt 主版本的 PyQt 或 PySide。旧版 Plasma 路径还需要 KConfig 命令与 `dbus-send`，探测和写入都要启动子进程 |
| 直接复用 sysproxy 库，或用 Go 编排桌面命令 | 代码量少，适合已知镜像或只做一次启停的程序 | 依赖命令、版本和文本输出。逐键写入有中间状态，`gsettings get` 返回的有效值不能单独说明该键是否有[用户覆盖](https://docs.gtk.org/gio/method.Settings.get_user_value.html)。仅把模式改为关闭会留下接管时写入的端点 |
| 用 CGO 或动态加载调用 GIO、Qt | 需要完整 GSettings、KConfig 兼容性，且能管理二进制依赖的桌面包 | CGO 与发布目标冲突。`purego` 可关闭 CGO，但 [Linux 的动态加载入口](https://github.com/ebitengine/purego/blob/3285936baefd47c19d8189973c7cb0349c6a77e4/dlfcn_nocgo_linux.go)仍引入动态依赖，Qt C++ 接口也需要适配 |
| Go 直接访问当前桌面的配置与会话服务（采用） | 静态单文件，查询无需启动外部命令。能区分用户值和继承值，按后端一次提交 | 需要维护 KConfig 和 GVDB 的有限子集，dconf 写入协议也有版本风险。遇到未知格式时停止操作，保留原配置并说明原因 |

[桌面门户的 ProxyResolver](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.ProxyResolver.html)只提供按 URI 查询代理的接口，无法用来设置和恢复桌面配置。修改 Shell 启动文件、系统全局环境或网络设备也不属于此组件。

## 参考实现

- [Clash Verge Rev 的依赖版本](https://github.com/clash-verge-rev/clash-verge-rev/blob/92a65dbb3833f583a7c47f7c0773cbeffa8baa6c/src-tauri/Cargo.toml#L74)对应其维护的 [sysproxy-rs 0.7.3](https://github.com/clash-verge-rev/sysproxy-rs/blob/995ad8130bc6b9c5afb6ee46196dc60111baae76/src/linux.rs)。它按桌面调用 KConfig 或 GSettings 命令，在 KDE 上也尝试写 GTK 应用可能读取的设置。与[上游 sysproxy-rs](https://github.com/zzzgydi/sysproxy-rs/blob/4d4ed19800385bad3e1d4174ff3ac33acc2fcf1d/src/linux.rs)相比，该分支还有 dconf 命令补写。客户端提供[可选代理守护](https://github.com/clash-verge-rev/clash-verge-rev/blob/92a65dbb3833f583a7c47f7c0773cbeffa8baa6c/src-tauri/src/core/sysopt.rs)。常驻客户端可以持续纠偏，终端管理器则要在下次启动后识别用户的修改。
- [sysproxy-go 的 Linux 实现](https://github.com/UruhaLushia/sysproxy-go/blob/24a6e2f3d17a4585317060867b74178a92e9502c/sysproxy/sysproxy_linux.go)拆分多值桌面标识，区分 KDE 5 和 6 的命令，写入后通知 KIO。这里采用分词和重载通知，收窄自动识别范围。例如它把 Xfce 和 niri 也归到 GNOME，单凭这种映射无法确认当前桌面应用会使用这些键。
- [FlClash](https://github.com/chen08209/FlClash/blob/3bd22c49e67c1ae805a6278d102bd317435ad844/plugins/native/rust/src/proxy/linux.rs)先处理端点，再启用模式，未知桌面尝试按可用命令选择后端。[sing-box](https://github.com/SagerNet/sing-box/blob/1914b7044e237153661c19205a4f9f9fc525354d/common/settings/proxy_linux.go)也根据命令是否存在决定写入路径，支持切换到发起 sudo 的用户。这些做法便于特定客户端覆盖混合环境，但同机可能装有多个桌面，lazyclash 的系统实例还必须独立于普通用户实例。
- 仅新增 [godbus/dbus v5.2.4](https://github.com/godbus/dbus/tree/v5.2.4)，复用其 D-Bus 认证、编解码和调用实现。该版本可用纯 Go 构建，[模块](https://github.com/godbus/dbus/blob/v5.2.4/go.mod)要求 Go 1.20，直接依赖的 `x/sys` 已在项目中。文件操作使用标准库、已有的 `x/sys/unix` 和项目的私有存储组件。

[gvariant-go](https://github.com/qiuzhiqian/gvariant-go/blob/5c47ed4eaa0bd45ee6c711b7d9e4fc89a512baed/README.md)覆盖更多 GVariant 类型，遇到部分非规范值会返回类型默认值。接管时若把损坏的配置读成默认值，可能覆盖用户的设置，因此这里仅实现受管键需要的类型并对格式错误返回失败。该库也无法代替 GVDB 索引、策略检查和 dconf 事务。

## 组件与边界

`internal/proxy/sysproxy` 只接收上下文、实例标识、混合端口和已经规范化的绕过项。`Inspect` 读取实际状态，`Set` 表示显式操作，`Reconcile` 只修正本实例仍在接管的设置。`internal/app` 验证当前 Mihomo 的身份、运行状态、监听和认证条件，负责把结果交给 CLI 与 TUI。代理组件无需依赖 Mihomo API、服务管理器、命令行或界面。

1. **保留账号和会话核验，减少对启动方式的假设。** 直接向系统总线上的 logind 查询当前进程。进程已归属的会话必须是本账号活动的本地图形登录。[用户管理器拉起的进程可能不属于登录会话](https://www.freedesktop.org/software/systemd/man/latest/sd_pid_get_session.html)。对这种情况，仅允许普通账号唯一的合格登录。系统没有登录管理器时，要求用户总线上有能确认桌面的 Shell 服务。无法通信、已知远程登录和身份冲突都不会触发这个回退。写入前再次核验会话。
2. **保留原值和归属，按需核对。** 只接管关闭状态。每个配置库保存一份私有记录，包含受管字段、是否为用户覆盖、实例、端口及绕过项。跨实例使用同一把文件锁。中断后只接受完整的旧目标或新目标，一旦确认其中一个生效，就不再把另一个当作本实例的设置。外部修改任一受管字段时整组停止自动写入，显式解除接管只清除本实例记录。
3. **把提交交给后端。** GSettings 桌面通过 [dconf Writer](https://github.com/GNOME/dconf/blob/264e6598863fc1d9ad6edb4c58d86f82ea669927/service/ca.desrt.dconf.xml) 一次写入或重置变化的键。Plasma 只替换一个文件，另记 KIO 重载是否需要重试。两者均在写前比较，再重新打开配置读回。桌面与内核分别提交，桌面出错不回滚已经生效的内核操作。
4. **移除运行时脚本与发行版分支。** 使用有序桌面标识、登录信息、实际会话服务和后端能力。无需调用 `loginctl`、`gsettings`、`dconf`、`kreadconfig`、`kwriteconfig` 或 `dbus-send`。不启动临时总线，不查找其他账号的进程环境，不在多个配置库上试写。

## 两个后端的维护重点

**GSettings**　通过 [GVDB v0 索引](https://github.com/GNOME/gvdb/blob/93b9891602b0428e1303ba6e94b46de6a11314f8/gvdb/gvdb-format.h)按名称查找已编译的 [schema](https://github.com/GNOME/gsettings-desktop-schemas/blob/4b10327f13edc06b7982f8c865375f6fde013ef0/schemas/org.gnome.system.proxy.gschema.xml.in)、系统默认值、管理员锁和用户值。只读必要键，不转储数据库，也不读取认证用户名和密码。写入时只编码字符串、字符串数组、布尔和端口所需的 GVariant 类型。使用 [dconf 的 `a{smv}` 变更集](https://github.com/GNOME/dconf/blob/264e6598863fc1d9ad6edb4c58d86f82ea669927/common/dconf-changeset.c#L617)交给用户写入服务，由服务发布并通知客户端。dconf 数据库从不由 lazyclash 直接改写。

这些格式属于上游实现细节。新格式、新的 [profile 类型](https://github.com/GNOME/dconf/blob/264e6598863fc1d9ad6edb4c58d86f82ea669927/engine/dconf-engine-profile.c)或不一致的写入路径都需要重新验证。回归依据包括由 GLib 独立生成的字节样本、真实编译的策略库、隔离的 dconf 写入服务和桌面中持续运行的客户端。底层没有原子的条件写入，最后比较和提交之间仍可能有并发改动。

**Plasma**　按配置优先级合并 `kioslaverc`，只改 `[Proxy Settings]` 下的七个键。使用兼容 [KConfig](https://github.com/KDE/kconfig/blob/80c6aab416c12a707ed5965bdaa5514c6114dbce/src/core/kconfiginibackendreader_p.h) 的 [Qt 文件锁](https://github.com/qt/qtbase/blob/6.8/src/corelib/io/qlockfile_unix.cpp)，重新核对各层文件后同目录原子发布。无法无损解释的键修饰、重复字段或锁定项都会阻止接管。配置提交后发送 [KIO 重载信号](https://github.com/KDE/kio-extras/blob/b9b00e8d0d528c0034c70a99826cd7a7eeea3bd6/kcms/proxy/ksaveioconfig.cpp)。不遵守 Qt 锁的写入者仍可能与最后一次发布竞争。[Qt、KIO 和 libproxy](https://github.com/KDE/kio-extras/blob/b9b00e8d0d528c0034c70a99826cd7a7eeea3bd6/kcms/proxy/README.md)的读取与缓存行为各异，配置读回与客户端流量需要分开验收。
