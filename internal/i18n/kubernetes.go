package i18n

type KubernetesMessages struct {
	PickLookupScope, SearchName, NoNameMatch                                                                             string
	RestartPod, ConfirmRestartPod, RestartRequested, RestartTargetChanged                                                string
	EditConnection, KeepToken, ConnectionChanged, DuplicateConnection, AliasHint, ContextNames, PasteConfig, EnterConfig string
	CommitCreate, CommitEdit, WriteSuccess                                                                               string
	NewObject, EditObject, Review, BackEdit, ImportYAML, PartialCreate, ManifestTooLarge, ConflictHint                   string
	LogSnapshot, FollowLogs, StopFollow, FollowEnded, NoWorkloadPods                                                     string
	AllNamespaces, UseNamespace, QualifiedName, EmptyScope, LimitedScope, NamespaceLimited, AllWorkloads                 string
	Sections                                                                                                             [6]string
	ClusterActions                                                                                                       string
	NewCluster, FirstCluster, EmptyHint, Import, ConfigSource, DefaultSource, Browse, FilesCount, CustomCA               string
	ClusterName, Server, CAFile, ChooseCA, ChooseToken, PasteToken, AddCluster                                           string
	NeedName, NeedHTTPS, NeedNamespace, NeedToken, NeedCAPath                                                            string
	Terminal, FilePath, Upload, Download, CancelTransfer, Transferred, DownloadProgressFmt                               string
	Clusters, Remove, Alias, Rename, SaveAlias                                                                           string
	Resource, Name, Get, Forbidden                                                                                       string
	Default, Open, Trust, Context, Namespace, Load, Next, Empty, Loading                                                 string
	Pod, Status, Ready, Restarts, Container, Previous, NoLogs, PickPod                                                   string
}

var englishKubernetes = KubernetesMessages{
	RestartPod: "Restart Pod", RestartTargetChanged: "Select the Pod again to restart it.", ConfirmRestartPod: "Restart %s in cluster %s? Kubernetes will evict this Pod. Traffic may be interrupted until its replacement is ready.", RestartRequested: "Restart requested for %s. Refresh the list to see its replacement.",
	EditConnection: "Edit connection", KeepToken: "Leave empty to keep the saved token", ConnectionChanged: "This connection changed. Reopen it to edit the latest version.", DuplicateConnection: "This connection already belongs to another cluster entry.",
	AliasHint: "Optional", ContextNames: "Name contexts…",
	PasteConfig: "Enter kubeconfig", EnterConfig: "Enter kubeconfig YAML to import contexts.",
	CommitCreate: "Create", CommitEdit: "Save changes", WriteSuccess: "Saved successfully (%d).",
	NewObject:        "Create resource",
	EditObject:       "Edit resource",
	Review:           "Review changes",
	BackEdit:         "Back to editor",
	ImportYAML:       "Import YAML file",
	PartialCreate:    "Successfully created %d. The remaining documents are still in the editor.",
	ManifestTooLarge: "The manifest file exceeds 4 MiB.",
	ConflictHint:     "The object changed. Reopen it to edit the latest version.",
	LogSnapshot:      "Snapshot", FollowLogs: "Follow logs", StopFollow: "Stop following", FollowEnded: "Log stream ended", NoWorkloadPods: "No Pods owned by this workload.",
	AllNamespaces:    "All namespaces",
	UseNamespace:     "Use namespace ",
	QualifiedName:    "namespace/name",
	EmptyScope:       "No matching resources.",
	LimitedScope:     "Showing resources available to this account in known namespaces.",
	NamespaceLimited: "Type a known namespace to open it.",
	AllWorkloads:     "All workloads",
	PickLookupScope:  "Select a matching row, or choose a specific resource type and namespace to look up the name.",
	SearchName:       "Search name or namespace/name", NoNameMatch: "No matching resources in the browsed list.",
	Sections:       [6]string{"Workloads", "Networking", "Configuration", "Storage", "Access control", "Cluster"},
	ClusterActions: "Cluster actions",
	NewCluster:     "Add cluster", FirstCluster: "Connect your first cluster", EmptyHint: "Use a local kubeconfig or an API server token.", Import: "Import clusters", ConfigSource: "Configuration file", DefaultSource: "Default kubeconfig", Browse: "Choose files…", FilesCount: "%d files selected", CustomCA: "Custom CA certificate",
	ClusterName: "Cluster name", Server: "API server", CAFile: "CA certificate path (optional)", ChooseCA: "Choose CA file", ChooseToken: "Choose token file", PasteToken: "Enter token", AddCluster: "Save cluster", NeedName: "Enter a cluster name.", NeedHTTPS: "Enter an HTTPS API server URL without credentials, query or fragment.", NeedNamespace: "Enter a valid namespace.", NeedToken: "Enter the token value or select a local token file.", NeedCAPath: "Choose a CA certificate or enter its absolute path.",
	Terminal: "Terminal", FilePath: "Absolute container file path", Upload: "Upload", Download: "Download", CancelTransfer: "Cancel", Transferred: "Transfer complete.",
	DownloadProgressFmt: "Downloaded %s / %s (%d%%)",
	Alias:               "Display name", Rename: "Rename", SaveAlias: "Save name", Clusters: "Clusters", Remove: "Remove from workspace", Resource: "Resource", Name: "Resource name", Get: "Get by name", Forbidden: "Access denied for this request.",
	Default: "Use default kubeconfig", Open: "Add kubeconfig files", Trust: "Choose a trusted kubeconfig. Its authentication settings can run local programs.",
	Context: "Context", Namespace: "Namespace", Load: "Load list", Next: "Next page", Empty: "No matching resources in this namespace.", Loading: "Loading…",
	Pod: "Pod", Status: "Status", Ready: "Ready", Restarts: "Restarts", Container: "Container", Previous: "Previous logs",
	NoLogs: "The container returned no log output.", PickPod: "Select a Pod or enter its name to access a container.",
}
var chineseKubernetes = KubernetesMessages{
	RestartPod: "重启 Pod", RestartTargetChanged: "请重新选择要重启的 Pod。", ConfirmRestartPod: "重启集群 %[2]s 中的 %[1]s？Kubernetes 将驱逐此 Pod。新 Pod 就绪前，服务可能暂时中断。", RestartRequested: "已提交 %s 的重启请求。可刷新列表查看替代 Pod。",
	EditConnection: "编辑连接", KeepToken: "留空沿用已保存的令牌", ConnectionChanged: "连接已变更，请重新打开编辑。", DuplicateConnection: "此连接已属于另一个集群条目。",
	AliasHint: "可选", ContextNames: "按 context 命名…",
	PasteConfig: "填写 kubeconfig", EnterConfig: "请填写要导入的 kubeconfig YAML。",
	CommitCreate: "确认创建", CommitEdit: "保存变更", WriteSuccess: "已保存 %d 个资源。",
	NewObject:        "创建资源",
	EditObject:       "编辑资源",
	Review:           "预览变更",
	BackEdit:         "返回编辑",
	ImportYAML:       "导入 YAML 文件",
	PartialCreate:    "已创建 %d 个资源，编辑器中保留了剩余文档。",
	ManifestTooLarge: "清单文件超过 4 MiB。",
	ConflictHint:     "对象已被修改，请重新打开以编辑最新版本。",
	LogSnapshot:      "快照", FollowLogs: "实时日志", StopFollow: "停止跟随", FollowEnded: "实时日志已停止", NoWorkloadPods: "此工作负载下没有 Pod。",
	AllNamespaces:    "全部命名空间",
	UseNamespace:     "使用命名空间 ",
	QualifiedName:    "命名空间/资源名称",
	EmptyScope:       "没有匹配的资源。",
	LimitedScope:     "仅展示已知命名空间中当前账号可读取的资源。",
	NamespaceLimited: "可输入已知命名空间名称访问。",
	AllWorkloads:     "全部工作负载",
	PickLookupScope:  "请选择匹配的列表项，或选定具体的资源类型和命名空间后按名称读取。",
	SearchName:       "搜索名称或命名空间/名称", NoNameMatch: "当前资源列表中没有匹配项。",
	Sections:       [6]string{"工作负载", "网络", "配置", "存储", "访问控制", "集群资源"},
	ClusterActions: "集群操作",
	NewCluster:     "添加集群", FirstCluster: "连接第一个集群", EmptyHint: "使用本地 kubeconfig 或 API Server 的访问令牌连接。", Import: "导入集群", ConfigSource: "配置文件", DefaultSource: "默认 kubeconfig", Browse: "选择文件…", FilesCount: "已选 %d 个文件", CustomCA: "自定义 CA 证书",
	ClusterName: "集群名称", Server: "API Server 地址", CAFile: "CA 证书路径（可选）", ChooseCA: "选择 CA 文件", ChooseToken: "选择 Token 文件", PasteToken: "输入 Token", AddCluster: "保存集群", NeedName: "请输入集群名称。", NeedHTTPS: "请输入 HTTPS API Server 地址，地址中不能包含凭据、查询参数或片段。", NeedNamespace: "请输入有效的命名空间。", NeedToken: "请输入 Token 值或选择本地 Token 文件。", NeedCAPath: "请选择 CA 证书或输入其绝对路径。",
	Terminal: "终端", FilePath: "容器内文件的绝对路径（含文件名）", Upload: "上传", Download: "下载", CancelTransfer: "取消", Transferred: "文件传输完成。",
	DownloadProgressFmt: "已下载 %s / %s（%d%%）",
	Alias:               "集群显示名称", Rename: "重命名", SaveAlias: "保存名称", Clusters: "集群", Remove: "从工作区移除", Resource: "资源类型", Name: "资源名称", Get: "按名称读取", Forbidden: "当前身份无权执行此请求。",
	Default: "使用默认配置", Open: "添加 kubeconfig 文件", Trust: "请选择可信的 kubeconfig，其认证配置可以运行本地程序。",
	Context: "集群上下文", Namespace: "命名空间", Load: "加载列表", Next: "下一页", Empty: "此命名空间内没有该类型的资源。", Loading: "加载中…",
	Pod: "Pod", Status: "状态", Ready: "就绪", Restarts: "重启次数", Container: "容器", Previous: "上一次日志",
	NoLogs: "容器没有返回日志。", PickPod: "选择 Pod 或输入其名称以访问容器。",
}
var traditionalKubernetes = KubernetesMessages{
	RestartPod: "重新啟動 Pod", RestartTargetChanged: "請重新選取要重新啟動的 Pod。", ConfirmRestartPod: "重新啟動叢集 %[2]s 中的 %[1]s？Kubernetes 將驅逐此 Pod。新 Pod 就緒前，服務可能暫時中斷。", RestartRequested: "已提交 %s 的重新啟動請求。可重新整理清單查看替代 Pod。",
	EditConnection: "編輯連線", KeepToken: "留空沿用已儲存的權杖", ConnectionChanged: "連線已變更，請重新開啟編輯。", DuplicateConnection: "此連線已屬於另一個叢集項目。",
	AliasHint: "選填", ContextNames: "依 context 命名…",
	PasteConfig: "填寫 kubeconfig", EnterConfig: "請填寫要匯入的 kubeconfig YAML。",
	CommitCreate: "確認建立", CommitEdit: "儲存變更", WriteSuccess: "已儲存 %d 個資源。",
	NewObject:        "建立資源",
	EditObject:       "編輯資源",
	Review:           "預覽變更",
	BackEdit:         "返回編輯",
	ImportYAML:       "匯入 YAML 檔案",
	PartialCreate:    "已建立 %d 個資源，編輯器中保留了剩餘文件。",
	ManifestTooLarge: "清單檔案超過 4 MiB。",
	ConflictHint:     "物件已被修改，請重新開啟以編輯最新版本。",
	LogSnapshot:      "快照", FollowLogs: "即時日誌", StopFollow: "停止跟隨", FollowEnded: "即時日誌已停止", NoWorkloadPods: "此工作負載下沒有 Pod。",
	AllNamespaces:    "所有命名空間",
	UseNamespace:     "使用命名空間 ",
	QualifiedName:    "命名空間/資源名稱",
	EmptyScope:       "沒有相符的資源。",
	LimitedScope:     "僅顯示已知命名空間中目前帳號可讀取的資源。",
	NamespaceLimited: "可輸入已知命名空間名稱存取。",
	AllWorkloads:     "所有工作負載",
	PickLookupScope:  "請選取相符的清單項目，或選定具體的資源類型和命名空間後依名稱讀取。",
	SearchName:       "搜尋名稱或命名空間/名稱", NoNameMatch: "目前資源清單中沒有相符項目。",
	Sections:       [6]string{"工作負載", "網路", "設定", "儲存", "存取控制", "叢集資源"},
	ClusterActions: "叢集操作",
	NewCluster:     "加入叢集", FirstCluster: "連接第一個叢集", EmptyHint: "使用本機 kubeconfig 或 API Server 的存取權杖連線。", Import: "匯入叢集", ConfigSource: "設定檔", DefaultSource: "預設 kubeconfig", Browse: "選擇檔案…", FilesCount: "已選 %d 個檔案", CustomCA: "自訂 CA 憑證",
	ClusterName: "叢集名稱", Server: "API Server 位址", CAFile: "CA 憑證路徑（選填）", ChooseCA: "選擇 CA 檔案", ChooseToken: "選擇 Token 檔案", PasteToken: "輸入 Token", AddCluster: "儲存叢集", NeedName: "請輸入叢集名稱。", NeedHTTPS: "請輸入 HTTPS API Server 位址，位址中不能包含憑證、查詢參數或片段。", NeedNamespace: "請輸入有效的命名空間。", NeedToken: "請輸入 Token 值或選擇本機 Token 檔案。", NeedCAPath: "請選擇 CA 憑證或輸入其絕對路徑。",
	Terminal: "終端機", FilePath: "容器內檔案的絕對路徑（含檔名）", Upload: "上傳", Download: "下載", CancelTransfer: "取消", Transferred: "檔案傳輸完成。",
	DownloadProgressFmt: "已下載 %s / %s（%d%%）",
	Alias:               "叢集顯示名稱", Rename: "重新命名", SaveAlias: "儲存名稱", Clusters: "叢集", Remove: "從工作區移除", Resource: "資源類型", Name: "資源名稱", Get: "依名稱讀取", Forbidden: "目前身分無權執行此請求。",
	Default: "使用預設設定", Open: "加入 kubeconfig 檔案", Trust: "請選擇可信的 kubeconfig，其驗證設定可以執行本機程式。",
	Context: "叢集上下文", Namespace: "命名空間", Load: "載入清單", Next: "下一頁", Empty: "此命名空間內沒有這類資源。", Loading: "載入中…",
	Pod: "Pod", Status: "狀態", Ready: "就緒", Restarts: "重新啟動次數", Container: "容器", Previous: "上一次日誌",
	NoLogs: "容器沒有傳回日誌。", PickPod: "選擇 Pod 或輸入其名稱以存取容器。",
}
