package ruleshooks

// Actions is the subset of desktop actions used by this view.
type Actions interface {
	ExportRuleJSON(filename string, data string, done func(saved bool, err error))
}
