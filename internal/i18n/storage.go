package i18n

// StorageMessages is the object-storage page: its navigation row, the account
// editor, the bucket and object browser, and what its requests answer.
type StorageMessages struct {
	Title         string
	Description   string
	Empty         string
	EmptySub      string
	Add           string
	Edit          string
	Delete        string
	DeleteTitle   string
	DeleteBodyFmt string
	DeleteConfirm string
	Save          string
	Cancel        string
	Test          string
	Connecting    string
	ConnectedFmt  string
	Failure       string
	NoneSelected  string
	SecretMissing string

	// The editor's provider presets.
	ProviderAliyun  string
	ProviderTencent string
	ProviderOther   string

	// The editor's fields.
	FieldName         string
	FieldEndpoint     string
	FieldRegion       string
	FieldAccessKey    string
	FieldSecret       string
	FieldPathStyle    string
	FieldInsecure     string
	NameRequired      string
	EndpointRequired  string
	AccessKeyRequired string
	SecretRequired    string
	SecretKept        string

	// The browser.
	Buckets             string
	BucketsEmpty        string
	Loading             string
	ObjectsEmpty        string
	Up                  string
	Upload              string
	UploadTitle         string
	UploadFailed        string
	UploadedFmt         string
	Download            string
	DownloadTitle       string
	DownloadFailed      string
	DownloadedFmt       string
	RemoveObject        string
	DeleteObjectTitle   string
	DeleteObjectBodyFmt string
	Deleted             string
	DeleteFailed        string
	Link                string
	LinkCopied          string
	LinkFailed          string
	NewFolder           string
	FolderName          string
	ColumnSize          string
	ColumnModified      string
	ColumnCreated       string

	// The right-click menu's details dialog.
	Details            string
	Close              string
	DetailsObject      string
	DetailsFolder      string
	DetailsKind        string
	DetailsBucket      string
	DetailsInside      string
	DetailETag         string
	DetailStorageClass string
}
