# ShockDock

Windows 下的 DualShock 4 手柄状态查看与测试工具，使用 Go 和 MyGo 开发。

## 功能

- 支持原版 Sony DualShock 4 的 USB 和蓝牙连接、设备选择与热插拔。
- 实时显示按键、扳机力度、摇杆坐标和双指触摸轨迹。
- 查看电量与供电状态，电量不高于 20% 时发送系统通知。
- 呼叫手柄，分别测试左右振动马达并调整强度。
- 关闭或最小化窗口后驻留系统托盘；左键恢复窗口，右键可查看电量、开关 Xbox 360 模拟或退出。
- 手动断开蓝牙，或在未接通电源且闲置时自动断开。通过「断开」右侧菜单选择 5、10、15 或 30 分钟，默认 15 分钟。
- 将当前 DS4 模拟为 Xbox 360 手柄，支持游戏振动。连接所需的 ViGEmBus 驱动可在首次启用时按提示下载并安装。
- 通过 Windows 卸载 ShockDock 时，会一并卸载由 ShockDock 安装且仍匹配安装记录的 ViGEmBus 驱动。

闲置计时根据按键、摇杆和触摸操作更新，忽略轻微摇杆漂移。断开后可按 PS 键重新连接；USB 有线连接不支持主动断开。

## 开发

需要 Windows 和 Go 1.27.4 或更高版本，具体版本见 `go.mod`。

```powershell
go tool mygo dev ./cmd/shockdock
```

运行测试：

```powershell
go test ./...
```

## 构建

目标平台仅支持 Windows（`GOOS=windows`）。指定其他目标平台会在编译阶段报错。

```powershell
go tool mygo build ./cmd/shockdock
```
