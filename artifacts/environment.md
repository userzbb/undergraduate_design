# 开发环境预检

| 环境 | 已确认 |
|---|---|
| 主机 | Windows x64、PowerShell 7、Vivado 与 SDTGen 2026.2。工作区 `E:\Users\zizim\orca\workspaces` 映射为 `O:`，以缩短 Vivado 路径，登录时由 Run 注册表项恢复。 |
| 目标 | `xc7z020clg400-2`。已从 ALINX `course_s1/08_net_test` 原厂工程提取并读回 108 项板卡预设，包含 DDR3 和 MIO Bank 501 电压。 [项目板卡定义](../hardware/bd/boards/ax7z020_non_b/1.0/board.xml) · [PS7 预设](../hardware/bd/boards/ax7z020_non_b/1.0/preset.xml) |
| Linux 构建主机 | SSH 入口 `miku@192.168.159.150`（免密公钥登录）。原生 Ubuntu 24.04.5 LTS 虚拟机，x86-64，16 个逻辑 CPU、约 15 GiB 内存。150 GiB 虚拟磁盘已扩展至根文件系统，`df -hT` 显示 ext4 容量约 146 GiB；2026-12-22 镜像构建时可用 107 GiB。 |
| Linux 构建 | 主机依赖及 `en_US.UTF-8` 已就绪，AMD EDF `rel-v2026.2` 的 `default-edf.xml` 同步成功。`bitbake -p` 解析 6,380 个配方文件，0 个错误。已确认 `gen-machine-conf` 和三个 Xilinx layers 可用。 |
| 板卡 | 当前无实板。SD 启动、网口和采集性能验收留到有板时执行。 |

## Ubuntu EDF 预检结果

- EDF 根目录为 `~/Projects/ax7z020-edf-2026.2`。初始化脚本为 `sources/edf-init-build-env`，`BUILDDIR` 为 `sources/build`。
- BitBake 版本为 `2.18.0`。实际 `TMPDIR` 为 `sources/build/tmp`，所在文件系统是本地 ext4。`NATIVELSBSTRING` 为 `ubuntu-24.04`，已列入本次 EDF 的 `SANITY_TESTED_DISTROS`。
- `gen-machine-conf` 来自 `sources/sources/meta-xilinx/meta-xilinx-core/gen-machine-conf/`。`bitbake-layers show-layers` 返回 `meta-xilinx-core`、`meta-xilinx-standalone` 和 `meta-xilinx-standalone-sdt`。
- 首次解析被 AppArmor 的用户命名空间限制拦截。Ubuntu 虚拟机已加载 `/etc/apparmor.d/zcap-edf-bitbake`，仅对这份检出的 BitBake 授予 `userns`。复查系统级限制为 `1`，随后解析通过。日志保存于 EDF 根目录的 `sync.log`、`parse.log` 和 `layers.log`。
- 新机的板卡机器配置及 Linux 域设备树已生成。`gen-machine-conf` 启动原生工具构建时通过 `aa-exec -p zcap-edf-bitbake` 使用上述规则。内核模块链接及镜像验收见 T008、T020。

板卡来源的 SHA-256 为 `net_test.xpr` 的 `043f9bdc7131caa1d095f531eaa3316958cf393e2b8cb9226402f542b3156f76` 和 PS7 `.xci` 的 `a35b77b70538e0873408efb1115f19fd0909aa426d046d18efa5f6d3db55b0df`。
