package cloud

import "testing"

func TestUploadOrderUsesNumberedDiscsThenTracksThenNaturalNames(t *testing.T) {
	t.Parallel()
	items := []*cloudUploadItem{{Name: "10.m4a"}, {Name: "2.m4a"}, {Name: "a.m4a"}, {Name: "b.m4a"}, {Name: "c.m4a"}}
	items[2].probed.DiscNumber = 2
	items[3].probed.DiscNumber = 1
	items[4].probed.DiscNumber = 1
	items[4].probed.TrackNumber = 3
	sortCloudUploadItems(items)
	for i, want := range []string{"c.m4a", "b.m4a", "a.m4a", "2.m4a", "10.m4a"} {
		if items[i].Name != want {
			t.Errorf("item %d = %q, want %q", i, items[i].Name, want)
		}
	}
}
