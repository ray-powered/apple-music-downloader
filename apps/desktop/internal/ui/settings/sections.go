package settings

// PendingLabels are the labels of the keys in pending, in its order; a key
// with no label keeps its dotted name.
func PendingLabels(pending []string) []string {
	out := make([]string, 0, len(pending))
	for _, key := range pending {
		label := key
		for i := range ConfigFields {
			if ConfigFields[i].Key == key {
				label = ConfigFields[i].Label()
			}
		}
		out = append(out, label)
	}
	return out
}
