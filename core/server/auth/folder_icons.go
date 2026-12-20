package auth

import (
	"encoding/json"
	"errors"
	"regexp"
	"unicode/utf8"
)

// folderIconsPrefix starts one field per mail account, its id after the
// colon: the icon the person gave each folder, by server name.
const folderIconsPrefix = "folderIcons:"

const maxFolderIcons = 200

// The app owns the icons' names, so it can add one without the server
// knowing it.
var iconName = regexp.MustCompile(`^[a-z-]{1,32}$`)

// folderIcons accepts an object of up to maxFolderIcons folder names, each
// with an icon's name.
func folderIcons(raw json.RawMessage) (json.RawMessage, error) {
	reason := errors.New("must be an object of up to 200 folder names, each with an icon's name")
	var icons map[string]string
	if err := json.Unmarshal(raw, &icons); err != nil || icons == nil || len(icons) > maxFolderIcons {
		return nil, reason
	}
	for folder, icon := range icons {
		if n := utf8.RuneCountInString(folder); n == 0 || n > 1000 || !iconName.MatchString(icon) {
			return nil, reason
		}
	}
	return json.Marshal(icons)
}
