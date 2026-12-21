# 开发环境预检

| 环境 | 已确认 |
|---|---|
| 主机 | Windows x64、PowerShell 7、Vivado 与 SDTGen 2026.2。 |
| 目标 | `xc7z020clg400-2`。已从 ALINX `course_s1/08_net_test` 原厂工程提取并读回 108 项板卡预设，包含 DDR3 和 MIO Bank 501 电压。 [项目板卡定义](../hardware/bd/boards/ax7z020_non_b/1.0/board.xml) · [PS7 预设](../hardware/bd/boards/ax7z020_non_b/1.0/preset.xml) |
| Linux 构建主机 | Fedora 45 虚拟机，16 核、约 15 GiB 内存、8 GiB swap。使用 Podman 的 Ubuntu 24.04 容器，BitBake 构建目录位于本地 Btrfs。 |
| Linux 构建 | AMD EDF `rel-v2026.2` 的 `default-edf.xml` 已同步。BitBake 解析通过，`gen-machine-conf` 生成项目机器配置。已用同版本内核源码交叉编译 ARM 驱动对象及板端程序。 |
| 板卡 | 当前无实板。SD 启动、网口和采集性能验收留到有板时执行。 |

板卡来源的 SHA-256 为 `net_test.xpr` 的 `043f9bdc7131caa1d095f531eaa3316958cf393e2b8cb9226402f542b3156f76` 和 PS7 `.xci` 的 `a35b77b70538e0873408efb1115f19fd0909aa426d046d18efa5f6d3db55b0df`。
