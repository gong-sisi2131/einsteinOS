原样从 pod a2c4a1f8 拉回（2026-12-11 21:4x，`tar czf - -C /root/cyber_baseline results all.log`）。

- 文件名带 `--` 的是脚本修正主机名之前写的（proot 那一轮，09:55 起）；不带的是之后写的。
- `cc-a2c4a1f8-test.log`：proot 下的 bazel，09:57 启动，19:48 才进入分析阶段（50 个包、1006 个目标），之后被停掉。
- `all.log`：21:03 那一轮，fakechroot 的准备步骤因为下载 libfakechroot 时网络失败而停止。
