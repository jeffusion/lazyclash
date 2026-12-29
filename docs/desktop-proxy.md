# Linux 系统代理

在「概览 → 代理设置」打开「系统代理」即可让遵循当前桌面设置的应用使用 Mihomo。可在「设置 → 代理设置 → 系统代理」查看桌面、状态、端口及不可用原因。桌面代理、终端代理和虚拟网卡各自独立。

lazyclash 仍是一个 `CGO_ENABLED=0` 的 Go 可执行文件。日常使用无需 Python、PyGObject、PyQt、PySide、额外辅助程序或桌面命令行工具。系统仍需提供正在使用的桌面服务和配置。有关实现选择和参考项目，请看[技术方案](desktop-proxy-design.md)。

## 会话和范围

| 桌面 | 读取与写入路径 |
| --- | --- |
| KDE Plasma 5、6 | 使用 `kioslaverc` 的 `[Proxy Settings]` 组，提交后发送 KIO 重载信号。读取 `XDG_CONFIG_DIRS` 中的继承配置，只写自己的配置目录 |
| GNOME、Cinnamon、[MATE](https://github.com/mate-desktop/mate-control-center/blob/fa8342e70a00e64f8dc80d0440c2807381bbe961/capplets/network/mate-network-properties.c#L37-L80)、Budgie、Unity、Pantheon、UKUI | 识别 `org.gnome.system.proxy` 和各协议子 schema，要求标准 dconf 用户库、可用的写入服务和未锁定的代理键 |
| Deepin DDE | 使用 `com.deepin.wrap.gnome.system.proxy`，额外核对正在运行的 [Network1 服务](https://github.com/linuxdeepin/dde-network-core/blob/54bb16d6b2d20724c4b709a429e9b241ae15fd78/network-service-plugin/src/session/networkproxy.cpp)返回的模式、端点和绕过项，检查扩展认证开关 |
| Xfce、LXQt、LXDE、COSMIC 及无法确认后端的会话 | 不根据系统安装了哪些 GTK 或 Qt 组件选择代理。可以使用独立的终端代理 |

- 当前账号的活动本地图形登录可以使用 Wayland 或 X11，Wayland 下也可以使用本地 Xwayland 终端。同一账号的多个登录若共用配置库，会看到相同的设置。
- lazyclash 结合 `XDG_CURRENT_DESKTOP` 的有序标识、登录信息、会话环境和桌面服务判断后端。不会按发行版名称分支，也不会同时写入两套桌面配置。
- Budgie 的 `budgie-wm`、Unity 的 Compiz 和 Pantheon 的 Gala 也会注册 `org.gnome.Shell`。仅当登录或会话标识已指向相应桌面，且用户总线确认该名称和对应桌面服务由同一进程持有时，才把它视作兼容接口。单独的 `com.canonical.Unity` 不能证明正在使用 Unity，[Ubuntu Dock](https://github.com/micheleg/dash-to-dock/blob/ubuntu-dock/launcherAPI.js#L54-L65) 也会注册此名称。
- 使用 logind 时，优先核对进程所属登录。若终端由 `systemd --user` 启动且没有直接所属的登录，普通用户仅在有唯一合格的本地图形登录时可以继续。没有登录管理器时还需确认桌面 Shell 服务。桌面声明互相冲突时停止操作。
- 不借用 SSH、sudo、pkexec、tmux 或 screen 连接到的其他会话。root 只有直接登录自己的本地图形桌面才可管理自己的设置。系统实例不会代替普通用户切换桌面代理。

## 开启、还原与外部修改

开启前需要桌面代理处于关闭状态，Mihomo 归本实例管理并正在运行。lazyclash 核对控制 API 返回的混合端口、绑定地址和 LAN 访问规则，再向 `127.0.0.1` 发起免认证 SOCKS5 握手。手动代理、PAC、其他实例的接管及无法安全保存的旧值都会阻止新接管。

HTTP、HTTPS 和 SOCKS 共用混合端口。GSettings 留空 FTP 专用地址，GNOME 的 GIO 解析器可以回退到 SOCKS，其他解析器可能直连。KDE 对 FTP 使用 HTTP 代理。原有绕过列表会与 `localhost`、`127.0.0.1`、`::1`、公共规则和系统专用规则合并。Plasma 的反向例外列表表示应走代理的目标，不能当作普通绕过项。接管时暂时关闭反向模式，恢复时还原原列表和方向。[绕过规则](settings.md#绕过规则)

接管前将受管字段原值、用户覆盖标记、实例和目标写入 `$XDG_CONFIG_HOME/lazyclash/sysproxy/`，默认位于 `~/.config/lazyclash/sysproxy/`。共用 `/system/proxy/` 的桌面共用 `gnome.json`，Plasma 使用 `kioslaverc.json`。只接受当前账号持有、权限为 `0600` 且没有额外硬链接的普通记录文件。配置目录和接管记录所在的目录也必须属于当前账号，且仅允许该账号写入。组件不保存整份桌面配置、认证用户名或密码。仅在写入后重新读取并确认实际设置与目标一致时才显示「已开启」。

| 看到的状态或提示 | 如何处理 |
| --- | --- |
| 外部设置 | 先核对桌面控制中心。外部改过受管键时，选择「解除接管（保留外部设置）」只删除本实例记录，不覆盖当前配置。即使之后恢复成同样的端口和规则，也不会重新取得写权限。其他实例的记录需由原实例解除 |
| 未生效 | 桌面已回到原有设置。可在详情中清理接管记录 |
| 端点不可用 | 检查内核运行状态、混合端口、本机访问和认证策略。已接管时仍可恢复原设置 |
| 无法确认登录、显示服务或会话总线 | 退出远程连接、提权 Shell 或复用器，在当前图形桌面重新打开终端。检查用户 D-Bus 服务和 `HOME`、`XDG_RUNTIME_DIR`，不要复制其他会话的环境 |
| 桌面会话冲突 | 先核对登录桌面和终端中的桌面标识。如果有 `busctl`，可用 `busctl --user list` 查看 `org.gnome.Shell` 的 PID。Budgie 对照 `org.buddiesofbudgie.BudgieScreenshot`，Unity 对照 `com.canonical.Unity`，Pantheon 对照 `io.elementary.gala`。若名称分属不同进程，退出冲突的桌面登录后再试 |
| 桌面配置目录不安全 | 检查 `XDG_CONFIG_HOME`（默认 `~/.config`）的归属和写权限。即使会话识别正确，组可写的 `0775` 目录也会被拒绝。先核对共享需求，避免递归修改配置树的权限 |
| GSettings 或 dconf 不可用 | 检查桌面的代理 schema、写入服务和管理员策略。支持标准 `user-db:user` 叠加只读 `system-db`。可以使用绝对路径的 `XDG_CONFIG_HOME`，但桌面写入服务和终端必须指向同一目录。检查 `DCONF_PROFILE`，在桌面中重新登录。自定义数据库、内存后端、NFS 配置目录及未知格式会停止写入 |
| 无法核实 dconf 写入服务 | 检查用户 D-Bus、dconf 服务和当前账号访问该服务 `/proc` 信息的权限。若环境隔离策略不允许核实，使用终端代理 |
| 无法安全保留访问权限 | 检查 `kioslaverc` 或 `dconf/user` 的扩展访问控制列表（ACL）以及所在目录的默认 ACL。保留已有访问策略，可改用终端代理 |
| 接管记录损坏或权限异常 | 在控制中心核对当前桌面代理。先确认代理已经关闭或手动还原，并核对文件归属，再处理本账号的损坏记录。不要套用其他账号或其他实例的记录 |
| Plasma 配置无法安全更新 | 关闭正编辑代理的设置面板再试。检查 `kioslaverc` 归属、写权限、重复键、特殊转义和管理员锁。不要删除其他程序的锁或修改管理员策略 |
| 只有个别应用仍走旧路径 | 确认应用选择了跟随系统代理，再尝试新建连接或重新打开该应用。检查独立代理设置和环境变量。应用自身还需要支持桌面代理，例如缺少代理解析模块的 GIO 或未启用 libproxy 的 Qt Network 可能一直直连 |

两个后端均拒绝替换只读、软链接、有多个硬链接或其他账号也能写入的用户配置文件。dconf 服务有时在私有的 `0700` 目录内生成 `0664` 的数据库。此时其他账号无法通过目录访问文件，可以正常使用。文件带有扩展访问 ACL 或所在目录带有默认 ACL 时停止写入，以免替换文件后改变可访问它的账号范围。正常关闭时恢复用户原有覆盖，原本继承默认值的键恢复为继承。Plasma 还会保留无关配置和注释。

本实例观察到外部改动任一受管字段后，整组停止自动写入。如果外部程序在两次检查之间把值改动后又改回，组件无法识别中间的编辑。最后一次比较与提交之间也可能有其他写入，请避免同时用多个程序编辑桌面代理。

本版不读取或迁移旧接管记录。升级前请先用旧版本关闭已接管的桌面代理。若升级后仍有旧代理，可在桌面控制中心核对、关闭后再启用。

## 内核生命周期

| 事件 | 桌面行为 |
| --- | --- |
| 从本地图形会话明确停止 | 确认内核停止后，恢复仍由本实例接管的桌面设置。再次启动需要手动打开已关闭的系统代理。 |
| 重启、修改混合端口或重新加载设置 | 本地重启及端口设置提交后核对端点。TUI 和 `status --json` 读取快照时，也会用实际端口校正仍匹配的接管记录。新监听暂时无法确认时显示不可用，仍可手动关闭。混合端口已配置时，[启动期间暂报的零端口](runtime-lifecycle.md#状态与管理事务)会保留接管记录。 |
| 从 SSH 停止、卸载或改端口 | 操作只影响内核。回到可管理的桌面读取状态后，确认停止或卸载就还原，确认新端口就更新。 |
| lazyclash 退出、崩溃，或内核异常退出 | 桌面配置会保留。systemd 或内置监护进程按其重试策略处理内核异常退出。恢复同一监听后，桌面应用可继续连接。下一次本地桌面快照处理已确认的停止、失败或端口变化。 |
| 在关闭系统代理时中断 | 下次本地核对时，如果整组设置仍由本实例接管，就继续还原，即使内核已重新启动或监听暂时无法确认。若已还原，只处理尚未完成的 KIO 通知和记录清理。 |
| 系统重启 | 桌面数据库和归属记录都持久保存。登录后若内核已自启且端口相同，可继续使用，否则下一次可管理的桌面快照按实际状态还原或更新。 |

在没有本地 lazyclash 客户端观察的时段，旧代理可能继续指向尚未启动或已经停止的内核。桌面与内核分别提交。若内核变更已成功而桌面同步失败，界面保留内核的实际结果并显示桌面错误。

## 桌面与客户端支持

本次在 Debian 13 和 Ubuntu 24.04 的 x86_64 隔离环境中用独立账号运行真实桌面。Wayland 使用虚拟显示设备，X11 使用 Xorg 或 Xvfb。真实 Mihomo 测试通过 systemd 用户服务运行。每个客户端在同一进程内发起新请求。下表的 Plasma 测试在用户配置中预先设定了 `ProxyType=0` 和域名例外，另用全新账号测试了首次建文件的场景。

| 桌面 | 本次核验 |
| --- | --- |
| Plasma 6.3.6 Wayland | Qt 6.8.2 与 KF6 KIO 6.13 均完成直连、代理 A、代理 B、恢复直连和既有例外测试。Qt 和 KIO 也分别完成真实 Mihomo 流量核验，KIO 会短暂使用旧连接路径 |
| GNOME Shell 48.7 Wayland | GIO 2.84.4 完成两次端口、绕过项修改、用户值与继承值恢复、外部编辑保留和真实 Mihomo 流量核验 |
| GNOME Shell 48.7 X11 | Xorg 和 GNOME Shell 稳定运行后，同一 GIO 进程完成两次切换和恢复直连，绕过项与外部编辑均保留。独立读回确认已恢复关闭状态和原有端口 |
| Plasma 6.3.6 X11 | Qt 和 KIO 均完成两次端口与例外测试。KIO 另通过真实 Mihomo 流量核验 |
| Plasma 5.27.11 X11 | 无 logind 的桌面中，KF5 KIO 5.115 通过两次端口和例外测试，用户文件逐字节还原。Qt 5.15.13 文件锁与 Go 双向互认。该 Qt Network 构建禁用了 libproxy，独立的 Qt 客户端始终直连。改用 `kwriteconfig5` 写入后再启动客户端，结果相同 |
| MATE 1.26.1 X11 | 正常登录中完成识别、写入和还原，默认 GIO 2.84.4 仍直连。另在无 logind 的 MATE 会话中，Firefox ESR 153.5.1 同一标签页跟随两次端口切换并恢复直连，绕过项与外部修改均保留 |
| Xfce 4.20.2 X11 | 即使存在可写的 GNOME schema 也不接管。独立写入该配置后，默认 GIO 客户端继续直连 |

KIO 在 QEMU 软件模拟的 Plasma Wayland 中有一次换端口超出 6 秒。单独复测时，真实 Mihomo 的连接记录确认了直连、两个代理端口和恢复直连，启用、换端口和关闭后各重试了一次，均在原时限内完成。Plasma 面板在本轮测试中没有重启。另两次使用 KWin 虚拟输出的 Wayland 登录也通过了相同的流量检查。结果仅适用于相应的客户端版本和测试环境。

软件模拟的桌面在启动或高负载时曾触发 2 秒会话探测超时。GNOME X11 测试机还出现过桌面进程重启。降低显示负载并等待登录服务就绪后，按原时限复测通过。若出现会话总线不可用的提示，先检查桌面是否已正常响应，再重试。

### GNOME 兼容桌面与 GIO

在隔离的 x86_64 图形登录中，用同一 GIO 客户端发起新连接，依次检查直连、两个代理端口、恢复直连及绕过项。下表最后一列只替换该客户端加载的 libproxy 和配套后端，保留原桌面标识。除 DDE 使用 Deepin 25 外，客机均为 Ubuntu 24.04。

| 桌面与会话 | 默认 GIO | 客户端加载 libproxy 0.5.12 |
| --- | --- | --- |
| Budgie X11，`Budgie:GNOME` | 跟随两次切换并恢复 | 未替换，默认使用 GNOME 解析器 |
| Cinnamon X11，`X-Cinnamon` | 始终直连 | 跟随切换并恢复，FTP 仍直连 |
| Pantheon X11 和 Wayland，`Pantheon` | 始终直连 | 跟随切换并恢复，FTP 仍直连 |
| Unity X11，`Unity:Unity7:ubuntu` | 始终直连 | 始终直连 |
| UKUI X11，`UKUI` | 始终直连 | 始终直连 |
| Deepin DDE X11，`DDE` | 始终直连 | 始终直连 |

在这些构建中，[glib-networking 2.80.0](https://github.com/GNOME/glib-networking/blob/2.80.0/proxy/gnome/gproxyresolvergnome.c#L322-L335) 和 [2.80.1](https://github.com/GNOME/glib-networking/blob/2.80.1/proxy/gnome/gproxyresolvergnome.c#L322-L335) 的 GNOME 解析器会检查 `XDG_CURRENT_DESKTOP` 是否包含 `GNOME`。表中仅 Budgie 满足此条件。其余五个桌面默认选中 `GLibproxyResolver`。Ubuntu 的 [libproxy 0.5.4](https://github.com/libproxy/libproxy/blob/0.5.4/src/backend/plugins/config-gnome/config-gnome.c#L61-L67) 和 Deepin 的 [0.5.9](https://github.com/libproxy/libproxy/blob/0.5.9/src/backend/plugins/config-gnome/config-gnome.c#L61-L67) 也有同样的条件，因此即使 GSettings 已写入代理，它们仍返回 `direct://`。[libproxy 0.5.12](https://github.com/libproxy/libproxy/blob/0.5.12/src/backend/plugins/config-gnome/config-gnome.c#L61-L70) 的对应模块还识别 Cinnamon、Pantheon 和 MATE。

独立写入同一组 GSettings 后，只给测试客户端的桌面标识追加 `:GNOME`，上述五个桌面的客户端均选用 `GProxyResolverGnome` 并读到代理。从 Budgie 的测试客户端移除 `:GNOME` 后则恢复直连。单设 `GIO_USE_PROXY_RESOLVER=gnome` 无法让这些版本跳过桌面检查。请勿全局修改桌面标识。若应用仍直连，检查该应用实际加载的解析器和库版本，或在支持手动代理的应用中填写 `127.0.0.1` 和当前混合端口。

Deepin 25 客机中的 DDE Shell、核心会话和 Network1 在运行，锁屏服务仍在启动。一次 Network1 读回失败后确认原配置已恢复，按原时限复测通过。另通过 Network1 修改 HTTPS 端点并在 dconf 中打开认证开关，两项外部修改在解除接管后都保留了。

### Budgie、Unity 和 Pantheon 的实际流量

在 Budgie 10.9.1 X11、Unity 7.7.0 X11 和 Pantheon（Gala 8.6.2、Wingpanel 8.0.4）的 X11 与 Wayland 会话中，均复现过 `org.gnome.Shell` 导致的会话冲突。修复后四组均通过识别、代理切换、绕过项、外部修改保留和配置还原测试。

通过 Mihomo v1.19.36 的 `/connections` 核对了直连、两个混合入站端口和恢复直连。Budgie 使用默认 GIO 客户端，Unity 和 Pantheon 使用 Firefox ESR 153.5.1 的同一标签页。Wayland 测试使用虚拟输出、foot 和独立启动的 Gala 与面板，未覆盖完整 elementary OS 登录。

浏览器在断网客机内使用临时配置，测试时禁用了内容沙箱。软件模拟下 Firefox 首次启动曾超时，复测延长了浏览器初始化和首个直连响应的等待时间。Wayland 流量测试先等浏览器就绪再接入同一标签页。后续流量切换均使用原时限。

### 其他桌面的兼容性参考

下表保留旧版本的实测记录，便于复测不同客户端。它们不代表本次实现已在这些组合上全部通过。

| 桌面与验证环境 | 实际客户端与结果 |
| --- | --- |
| GNOME Wayland，Debian 12 arm64，GNOME Shell 43.9、foot | 同一个默认 GIO 客户端依次直连、走 A、走 B、恢复直连。自定义绕过与本机绕过在切换期间均保留。 |
| Plasma 5.27，Debian 12 arm64，X11 | KF5 KIO 和 Chromium 156 的已开窗口能跟随端口。该发行版的普通 Qt 5 Network 未链接 libproxy，单独的 QNetworkAccessManager 持续直连。 |
| Plasma 6.3，Debian 13 arm64，X11 | 使用 Qt 6.8.2、KF6 KIO 6.13 和 Chromium 156 分别验收。已有配置显式关闭时，三种客户端均能从直连切换到 A、B，再恢复直连。 |
| Cinnamon 6、MATE 1.26、Unity 7.7，Ubuntu 24.04 arm64，X11 | 各自的原生控制中心使用同一组 GSettings 键。三个会话中的 Firefox ESR 153 均跟随端口并恢复直连，在该发行版使用默认 GLibproxyResolver 的 GIO 客户端则保持直连。 |
| Budgie 10.9，Ubuntu 24.04 arm64，X11 | 会话声明 `Budgie:GNOME`。Firefox 和默认 GIO 客户端均跟随端口，原有的绕过项和外部修改保留。 |
| UKUI，Ubuntu 24.04 arm64，X11 | UKUI 控制中心 3.22 使用 GSettings。实际 UKUI、UKWM 和 xterm 会话中，Firefox 和 Chromium 均跟随端口。默认 GIO 客户端保持直连。[UKUI 控制中心](https://github.com/ukui/ukui-control-center/blob/6730b4605f16bc714288cc7c97b0da4425697257/plugins/network/proxy/proxy.cpp) |
| Pantheon，Fedora 43 arm64，Wayland | 在 Gala 8.4、Wingpanel 8.0 和 foot 中，默认 GIO 与 Firefox ESR 153 均跟随端口并恢复直连。已有绕过项和外部编辑保留。libproxy 0.5.12 的 FTP 解析始终为直连。此项覆盖 Pantheon 合成器及面板，未测试完整 elementary OS 发行版会话。[Pantheon 控制中心](https://github.com/elementary/switchboard-plug-network/blob/db01b23b98ee61a34861370e6c33f79f469d0bad/src/Widgets/Proxy/ProxyConfigurationPage.vala) |
| Deepin DDE 6.2.1，Arch Linux x86_64，X11 | LightDM、DDE Shell、KWin 和官方 Network1 插件中，Firefox 161 跟随端口并恢复直连。通过 DDE 接口在外部改写 HTTPS 并启用认证后，DDE 与 GNOME 视图均保留修改。Arch 原包缺少此插件时，只有可写 schema，无法启用。正向测试使用从上游源码构建的插件，未测试 Deepin 官方发行镜像。[DDE 网络服务](https://github.com/linuxdeepin/dde-network-core/blob/37be1be475c96a2178f8a4200343526565a80529/network-service-plugin/src/session/networkproxy.cpp) |

Plasma 客户端需要区分两种起始状态。新请求仍走旧路径时，先重新打开应用。lazyclash 关闭代理时保留原有的配置与继承关系。测试机使用 libproxy 0.5.9，上游的 [KDE 配置读取实现](https://github.com/libproxy/libproxy/blob/0ac628598eb742f697b692014ae204eca0f75512/src/backend/plugins/config-kde/config-kde.c#L82-L163)在成功打开文件后才安装监视器，读到 `ProxyType` 才会更新对应的缓存值。

- **应用启动时没有 `kioslaverc`**。本次在 Plasma 6 Wayland 新账号上，先打开 Qt 或 KIO 客户端，再首次启用代理，两者在测试时限内都仍然直连。先开启代理再启动客户端，两者都能从代理 A 切到 B，关闭后恢复直连。四次退出测试后均确认临时创建的配置文件已删除。另有 Chromium 在文件删除后保留旧路径的历史记录。
- **文件已存在，`ProxyType` 来自继承**。本次 Qt 和 KIO 均能从 A 切到 B。关闭后文件已逐字节还原，测试进程仍将新请求发往 B。

### 核对流量路径

真实内核测试将源站绑定到客机的 IPv4 地址，核对本机路由后用独立路径标识请求。源站暂停响应时，测试在 Mihomo `/connections` 中匹配目的地址、目的端口和混合入站端口，随后校验源站响应。开启前和关闭后的直连请求也必须到达源站。

端口由测试动态分配。部分 KDE 客户端在配置变更后的首个请求仍会失败或走旧路径，验收允许应用在六秒内用新请求重试，每次均重新校验流量去向。

核对混合端口时同时检查 Mihomo 的绑定地址及 LAN 访问规则，避免将同端口上的其他回环监听认成本实例。[Mihomo 运行配置](https://github.com/MetaCubeX/mihomo/blob/v1.19.33/hub/executor/executor.go#L122)

### 未提供开关的环境

| 桌面 | 接口与验证边界 |
| --- | --- |
| Xfce 4.18 | Xfsettingsd 管理桌面外观和输入等设置，未找到统一的桌面 HTTP/SOCKS 代理接口。在实际 Xfce 登录中写入已安装的 GNOME schema 后，默认 GIO 应用仍然直连，lazyclash 不启用系统代理。[Xfce 设置组件](https://docs.xfce.org/xfce/xfce4-settings/start) |
| LXQt 1.4 | 会话管理器能保存启动环境。已经运行的进程保留各自的环境。在实际 LXQt 登录中改写 GNOME schema 后，默认客户端仍直连。lazyclash 保留独立的终端代理入口。[LXQt 会话环境](https://github.com/lxqt/lxqt-session/blob/master/README.md#environment-advanced) |
| COSMIC | 上游有全局代理设置的跟踪项，未找到桌面及运行中应用共同遵循的手动 HTTP/SOCKS 读写接口。此项为上游接口评估。[COSMIC 设置跟踪](https://github.com/pop-os/cosmic-settings/issues/1908) |
| LXDE、独立窗口管理器 | 未确认可同时设置代理、绕过并通知运行中应用的原生接口。程序不会从当前会话安装了哪些 GTK 或 Qt 库推断支持。 |

### 重跑验收

从仓库根目录执行。常规 Go 测试不修改真实桌面。原生客户端仅供集成测试，CMake 会按可用的 GIO、Qt 和 KF 开发包构建对应客户端。`dconf` 命令可用于额外的策略编译和认证开关测试。安装 `setfacl` 后会增加文件和目录 ACL 验证。隔离测试还会使用 `dbus-run-session` 和 GIO 的桌面代理解析器。在最小环境中检查 `glib-networking` 是否提供了对应模块。Plasma 5 可优先选择 `kio_client` 测试。

```sh
export CGO_ENABLED=0
out=$(mktemp -d)
cmake -S internal/proxy/sysproxy/testdata -B "$out"
cmake --build "$out"
go test ./internal/proxy/sysproxy -count=1
LAZYCLASH_TEST_DESKTOP_CLIENT="$out/qt_client" go test ./internal/proxy/sysproxy -run '^TestQtLockInteroperability$' -count=1 -v
LAZYCLASH_TEST_DESKTOP_PROXY=isolated LAZYCLASH_TEST_DESKTOP_CLIENT="$out/gio_client" \
  go test ./internal/proxy/sysproxy -run '^Test(GnomeSessionIntegration|DconfWriterUsesTheObservedDatabase)$' -count=1 -v
```

在桌面终端中可只读检查测试客户端的解析器和首选代理。第二条命令仅解析路由，不会访问目标站点。输出可能包含代理凭据，分享前请脱敏。

```sh
"$out/gio_client" --resolver
"$out/gio_client" http://desktop-test.invalid
```

以下测试会修改当前账号的桌面设置。仅在一次性的本地图形登录中运行，选择对应桌面的命令。测试结束核对控制中心的原设置和临时服务清理情况。

```sh
# GNOME 或采用相同 schema 的桌面
LAZYCLASH_TEST_DESKTOP_PROXY=session LAZYCLASH_TEST_DESKTOP_CLIENT="$out/gio_client" \
  go test ./internal/proxy/sysproxy -run '^TestGnomeSessionIntegration$' -count=1 -v

# Plasma 6，可将 qt_client 换成 kio_client。Plasma 5 使用 plasma5
LAZYCLASH_TEST_DESKTOP_PROXY=plasma6 LAZYCLASH_TEST_DESKTOP_CLIENT="$out/qt_client" \
  go test ./internal/proxy/sysproxy -run '^TestPlasmaClientIntegration$' -count=1 -v

# 用本地已有的 Mihomo 可执行文件运行真实用户服务。按实际环境选择客户端
go build -o "$out/fixture" ./scripts/fixture
export LAZYCLASH_TEST_FIXTURE="$out/fixture" LAZYCLASH_TEST_MIHOMO=/absolute/path/to/mihomo
LAZYCLASH_TEST_DESKTOP_TRAFFIC=1 LAZYCLASH_TEST_DESKTOP_CLIENT="$out/gio_client" \
  go test ./internal/app -run '^TestLiveDesktopProxyTraffic$' -count=1 -v -timeout 45m
```

- 验证既有的 Plasma 绕过项时，让 `lc-desktop-bypass.test` 只解析到客机的非回环 IPv4 地址，先在桌面例外中加入该域名，再设置 `LAZYCLASH_TEST_PLASMA_BYPASS=lc-desktop-bypass.test`。首次建文件的场景可用 `LAZYCLASH_TEST_CLIENT_START_ENABLED=1` 验证已开启后启动的应用。
- 设置 `LAZYCLASH_TEST_DESKTOP_SESSION` 后运行 `TestLiveDesktopSession`。按实际桌面填入 `kde`、`gnome`、`cinnamon`、`mate`、`budgie`、`unity`、`deepin`、`pantheon` 或 `ukui`。同账号 SSH 和 sudo Shell 下分别设为 `none` 验证拒绝。Xfce 或 LXQt 可另设 `LAZYCLASH_TEST_UNSUPPORTED_DESKTOP=1` 配合 GIO 客户端运行 `TestUnsupportedDesktopGSettingsIntegration`。
- Deepin 可用 `LAZYCLASH_TEST_DESKTOP_PROXY=deepin-session` 运行 `TestDeepinSessionIntegration`，缺少服务时用 `deepin-no-service` 验证不开放开关。测试会用到 `dconf`、`gsettings` 和 `gdbus`。
- 可选浏览器用例使用测试机的 Python 3 标准库。Chromium 另需匹配版本的 ChromeDriver，入口为 `LAZYCLASH_TEST_BROWSER_PROXY=kde` 与 `TestChromiumClientIntegration`。Firefox 入口为 `LAZYCLASH_TEST_DESKTOP_FIREFOX=/usr/bin/firefox-esr`（按实际路径设置） 与 `TestDesktopFirefoxIntegration`，要求客机将 `lc-desktop-origin.test` 和 `lc-desktop-bypass.test` 分别解析到 `127.0.0.2` 和 `127.0.0.3`。
- 仅在已确认默认 GIO 解析器始终直连的环境使用 `LAZYCLASH_TEST_GIO_STAYS_DIRECT=1` 断言此行为。只有 FTP 直连时使用 `LAZYCLASH_TEST_GIO_FTP_DIRECT=1`。
