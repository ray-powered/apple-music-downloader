package ruleshooks

type HookSnap struct {
	Key           string
	Name          string
	Type          string
	Preset        string
	Origin        string
	Enabled       bool
	HooksEnabled  bool
	PresetFound   bool
	PresetKind    string
	PresetName    string
	EventsMask    uint16
	JobTypesMask  uint8
	StatsOK       int
	StatsFail     int
	TestHas       bool
	TestRunning   bool
	TestSucceeded bool
	TestErr       string
	TestAtNano    int64
}
