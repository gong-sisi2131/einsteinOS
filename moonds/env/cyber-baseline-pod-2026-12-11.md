# Cyber 基线：pod a2c4a1f8 实测记录（2026-12-11）

moonds 的完成标准是 Apollo Cyber 自己的测试（`//cyber/...`）。本文件记录在 pod 上测这条基线时实测到的环境事实，以及每一步为什么这样做。脚本是同目录的 `scripts/cyber_baseline.sh`。

## 固定版本

| 项目 | 值 |
|---|---|
| Apollo commit | `d53aa3da47a06a08e6d0cd175d5623a34fa0d6aa` |
| Apollo dev 镜像 | `registry.baidubce.com/apolloauto/apollo:dev-x86_64-18.04-20240620_1444`（28 层，8.68 GB，config `sha256:035c8f90…f43`） |
| 镜像内 | Ubuntu 18.04.5、bazel 5.2.0、Fast-RTPS 1.5.0（加 Apollo 补丁）位于 `/usr/local/fast-rtps` |
| 测试命令（Apollo 自己打印的） | `bazel test --config=cpu --config=unit_test --define ENABLE_PROFILER=true --action_env APOLLO_CONF_PATH=/apollo --copt=-mavx2 --host_copt=-mavx2 --jobs=128 '--local_ram_resources=HOST_RAM*0.7' -- //cyber/...` |

## pod 环境（`cyber_baseline.sh env` 实测）

- **机器**：Ubuntu 20.04.6，内核 5.15.0-119，128 核，503 GiB 内存，磁盘 2.9 TB 可用。
- **没有容器运行时**：docker、podman、nerdctl 都没有，也没有 docker.sock。
- **AppArmor `docker-default (enforce)`**：没有 sys_admin；连 user namespace 里的 mount 也被拒（tmpfs、proc、bind 全部失败）。
- **可用的权限**：chroot、mknod、ptrace、user namespace。Seccomp 关闭。
- **`/dev/shm` 只有 64 MB**，不能调大。
- **pid 1 不回收孤儿进程**，结束的进程会变成僵尸留在进程表里，而 `kill -0` 对僵尸进程照样返回存在。脚本改为读 `/proc/<pid>/stat`，状态为 Z 的不算在运行。
- **代理**：`/etc/profile.d/proxy.sh` 通过 `ALL_PROXY` 生效。curl 和 git 认这个变量，Python 和 Java 不认。

## 网络（各来源实测）

| 来源 | 结果 |
|---|---|
| Docker Hub | 连不上（000） |
| `registry.baidubce.com` | 直连可用，约 4 MB/s。认证头时有时无；没拿到时，用实测到的 realm `https://registry.baidubce.com/service/token?service=harbor-registry` |
| GitHub codeload | 只能走代理，约 0.35 MB/s（直连 0.02 MB/s）；不支持续传 |
| Gitee API | 直连 200，代理 000；commit `d53aa3d` 已在 Gitee 镜像上 |
| Gitee 压缩包 | 匿名可下：302 跳到带签名的 `blazearchive` 地址，约 2.5 MB/s。连接会中途断开；有时不给长度、只回 200 |
| git（GnuTLS） | 对 github 和 gitee 都报 `gnutls_handshake() failed`，走不走代理都一样 |

**源码最终来源**：Gitee 压缩包直连，985 MB，第 2 次下载成功，经 gzip 和 Apollo 源码树结构检查。

## 运行方式的演变

1. **docker**：pod 上没有。
2. **chroot + 挂载**：AppArmor 拒绝 mount，失败。
3. **proot（ptrace）**：能跑，Apollo 的环境配置和 bazel 服务端都起来了。
   - 需要额外处理：镜像里的 sudo 在 proot 下无法加载插件，换成直接执行命令的替身（容器内本来就是 uid 0）；bazel 加 `--spawn_strategy=local`，因为 linux-sandbox 需要 mount。
   - 瓶颈：proot 的单线程拦截进程 100% CPU，bazel 的 JVM 有 157 个线程。
   - 最终数据：bazel 09:57 启动，到 19:48 才进入 `Analyzing: 1006 targets (50 packages loaded, 0 targets configured)`。10 小时只加载了 50 个包，一个编译都没开始。`//cyber/...` 共 1006 个目标。
4. **fakechroot（LD_PRELOAD）**：沙箱里用 18.04 rootfs 加 bazel 5.2.0 验证通过。
   - 编译用的是 rootfs 的 gcc 7.3（宿主机是 13.3），测试看到的是 `VERSION_ID="18.04"`。
   - 对同一批文件逐个读取元信息：fakechroot 0.03 秒，proot 0.12 秒。
   - 前提条件：
     - 镜像自己的 `libfakechroot.so`（18.04 版，按 apt 的方式校验签名和 sha256）；
     - 绝对软链接全部改为相对链接；
     - 一个"rootfs 宿主机路径 → rootfs 根目录"的相对链接；
     - 一个让 `/proc/self/exe` 返回程序本身的 shim；
     - `/dev/shm` 使用 rootfs 内的目录。
   - 21:03 第一次在 pod 上准备时失败，原因是网络：pod 的 apt 源（ustc）下载 InRelease 中途断开（curl 18），archive.ubuntu.com 返回空响应（curl 52），每个源只试了一次。修复：每个请求重试 5 次；仍然失败时，在 proot 下用镜像自己的 apt 安装 `libfakechroot`（签名由 apt 校验）。准备失败时脚本会停下，不会退回 proot 空跑。

## 与 Apollo 真实容器的差异

这几条会随基线结果一并写入 `results/<host>-environment.txt`：

- **运行方式**：用 fakechroot 运行解压出来的镜像，不是 docker（proot 留作备用）；
- **`/dev/shm`**：磁盘上的目录，不是 2 GB 的 tmpfs；
- **bazel**：`--spawn_strategy=local`；
- **sudo**：直接执行命令；
- **链接与路径**：镜像里的绝对链接改为相对链接，另加了自指链接和 `/proc/self/exe` shim。

## 结果放在哪里

pod 上的 `/root/cyber_baseline/results/`。pod 会被重置（58e31738 就被重置过），所以每次有新结果都要拉回本地或提交到仓库。
