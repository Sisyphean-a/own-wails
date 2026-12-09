package remotesend

// Flow: 按真实跨端契约合并事件，让故障注入观察当前文件状态而非仅观察差量包。
func snapshotObserver() func(Snapshot) Snapshot {
	var previous Snapshot
	return func(event Snapshot) Snapshot {
		if event.FilesDelta && event.OperationID == previous.OperationID {
			files := append([]File{}, previous.Files...)
			for _, update := range event.FileUpdates {
				files[update.Index] = update.File
			}
			event.Files = files
		}
		event.FilesDelta = false
		event.FileUpdates = nil
		previous = event
		return event
	}
}
