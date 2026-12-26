package cdnopt

// State records the open drawer, expanded result lists and retry for this session.
type State struct {
	// CdnOptOpen expands the inline Apple media CDN edge optimizer drawer
	// beneath download.media_cdn_ip; CdnOptNodesOpen expands the raw node table.
	CdnOptOpen             bool
	CdnOptRetried          bool
	CdnOptNodesOpen        bool
	CdnOptAlternativesOpen bool
}
