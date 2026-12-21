# tarkov-map 技术债体检与重构清单
基线 `master@101d9110799c744195db559813673660c28c4bc7`。本分支仅新增离线测试和本文，不改产品行为。

|优先级 / 证据|位置与影响|建议与验收|
|---|---|---|
|P1 · 已修复 (`4ef516b`)|web/phone.html:1825–1868：轮询每 3 秒派发，超时 8 秒，每次发出就递增代次；若每次请求都在下一次发起后才返回，所有成功回包都会丢弃，手机面板可持续空白/过期。|已在 `4ef516b` 改为普通刷新单飞并合并待刷新、强制刷新才替换代次。|
|P2 · 静态|internal/winos/mini_window.go:899 起的状态循环无取消出口，继续执行定时 HTTP 和窗口处理；HTTP 有 1.5 秒超时且响应体关闭。ui.go:773–789 的激活监听锁定 OS 线程后无限等事件，仅依赖进程生命周期。未实测退出泄漏。|将取消/停止事件和句柄所有者写清，在窗口销毁时取消并等待监听退出；测试同进程重复创建/关闭。|
|P2 · 部分已修复|internal/updater/update.go:145 的 StatusSnapshot 按值返回但 Msgs 共用切片。|已修复：`StatusSnapshot` 在锁内拷贝 `Msgs` 切片，并补充 `TestDebtStatusSnapshotCopiesMsgs`。待后续按需拆分子文件。|
|P2 · 部分已修复|internal/phone/board.go:167 `guideImgExists` 在读目录前即建空缓存，暂时读失败需等显式 Reset 才能重试；BuildBoard 约 379 行仍耦合多域聚合。|已修复缓存锁死：改为读目录成功后才发布局部构建的索引，并补充 `TestDebtGuideImgExistsRetriesAfterReadError`。BuildBoard 拆分留待后续重构。|
|P2 · 静态|web/app-tasks.js:2144、2215 分别驱动状态读取及可写的日志同步；后者检查隐藏状态，前者后台仍有 3 秒请求。web/app-route.js:1361 起有幂等初始化和单飞保护，但路由需求每 2.5 秒后台轮询与展示刷新同生命周期。|保存、事件应用不得合成无条件写；区分后台必须接收的手机路由请求和可暂停的展示刷新，恢复可见后只补读一次。|

### 可重复验证
- Node VM 抽取 phone.html 的原 loadBoard 函数；替身 fetch 保留 Promise。先起请求 A，再起 B，再让 A 返回 HTTP 200；依次对后续请求重复 10 次。实测 10 份成功回包均未渲染；停止发新请求，让最后一份返回，渲染 1 次。此为离线时序复现，不是实机网速测量。
- 新增 4 个 Go 测试：任务描述各分句与数量边界六种、8 个读者在攻略图清单轮换时并发查询、并发进度单调及失败后干净重领、810 组虚拟多屏坐标的可见面积与再夹紧幂等性。测试不接游戏、桌面或外部网络。
- Windows amd64 / Go 1.23.4；GOPROXY=off、GOSUMDB=off、GOTOOLCHAIN=local。go vet ./... 退出 0；go test ./... 全部 14 个包通过；go test -count=10 -run '^TestDebt' ./internal/phone ./internal/updater ./internal/winos 通过；tools/contract_check.py 全部 33 项通过。既有 HTTP 集成用例使用临时本机回环；三条新测试文件均不监听端口。
- 平台默认 CGO_ENABLED=0，无 -race 结论；未启动真实游戏、弹窗或测试托盘/窗口生命周期。