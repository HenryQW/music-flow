package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestProviderAlbumArtistNativeCredit(t *testing.T) {
	wire := `{"artist-credit":[{"name":"First","joinphrase":" & ","artist":{"id":"11111111-1111-1111-1111-111111111111"}},{"name":"Second","joinphrase":"","artist":{"id":"22222222-2222-2222-2222-222222222222"}}]}`
	credit, values, err := providerAlbumArtistCredit([]byte(wire))
	if err != nil || !reflect.DeepEqual(values, []string{"First", "Second"}) || len(credit) != 2 || credit[0].Joinphrase != " & " || credit[1].Joinphrase != "" {
		t.Fatalf("ordered native credit: %#v %#v %v", credit, values, err)
	}
	bad := []string{
		`{}`,
		`{"artist-credit":[]}`,
		strings.Replace(wire, `"artist-credit"`, `"Artist-Credit"`, 1),
		strings.Replace(wire, `"name":"First"`, `"Name":"First"`, 1),
		strings.Replace(wire, `"id":"11111111`, `"ID":"11111111`, 1),
		strings.Replace(wire, `"name":"First"`, `"name":"First","NAME":"First"`, 1),
		strings.Replace(wire, `"name":"Second"`, `"name":"First"`, 1),
		strings.Replace(wire, `"joinphrase":"","artist"`, `"joinphrase":" & ","artist"`, 1),
		strings.Replace(wire, `22222222-2222-2222-2222-222222222222`, `11111111-1111-1111-1111-111111111111`, 1),
	}
	for _, input := range bad {
		if _, _, err := providerAlbumArtistCredit([]byte(input)); err == nil {
			t.Errorf("accepted unsupported native input: %s", input)
		}
	}
}
