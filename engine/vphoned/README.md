# iOS 客体启动计时

补丁对应 [vphone-cli 2.17.1](https://github.com/Lakr233/vphone-cli/tree/1316940501398ea279f960ee7d838f93885730d4)
和该版本锁定的 [icli](https://github.com/owngoal-dev/icli/tree/bd25a1d08ce951e10ac4ee572f432550525bd353)。
在两个独立的源码副本上，先核对输入，再同时应用两份补丁。把 Xcode 工程的 icli 依赖指向修补后的本地包，按上游流程构建 vphoned。两个项目的 MIT 许可证随补丁保留。

```sh
patches="$PWD/engine/vphoned"
(cd "$ICLI" && shasum -a 256 -c "$patches/icli.sha256")
(cd "$VPHONE" && shasum -a 256 -c "$patches/vphone.sha256")
git -C "$ICLI" apply --check --whitespace=error-all "$patches/icli-launch.patch"
git -C "$VPHONE" apply --check --whitespace=error-all "$patches/vphone-launch.patch"
git -C "$ICLI" apply "$patches/icli-launch.patch"
git -C "$VPHONE" apply "$patches/vphone-launch.patch"
```

正常路径只在验证安装注册时扫描一次应用目录。前后两次 PID 采样使用 RunningBoard，
无法取得列表时沿用原方法。前台回执复用同一次启动的已验证焦点，弱匹配或超时再查。
超时时保留对启动前已运行进程的检查，设备锁定和系统拒绝仍沿原错误路径返回。

`apps.launch` 普通启动回执增加可选 `sinapis_timing`。三个微秒字段按客体单调时钟划分。
`preflight_us` 到提交系统请求为止，`launch_app_us` 计系统接受请求的耗时，
`foreground_us` 含等待前台与 PID 取证。用 `sinapisctl ios launch --timings` 查看结果。
URL 启动不报告前台成功。原版发布包的哈希和安装准入保持不变，客体补丁只随重新构建和验证的版本生效。
