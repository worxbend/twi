package twitch

import (
	"fmt"
	"net/url"
	"strings"
)

const twitchEmoteStaticURLTemplate = "https://static-cdn.jtvnw.net/emoticons/v2/%s/static/light/2.0"

// EmoteAssetRef is the ref for the Twitch emote with this ID: its static CDN
// image URL, or no URL when the ID is blank.
func EmoteAssetRef(id string) AssetRef {
	id = strings.TrimSpace(id)
	ref := AssetRef{Kind: AssetKindTwitchEmote, ID: id}
	if id != "" {
		ref.URL = fmt.Sprintf(twitchEmoteStaticURLTemplate, id)
	}
	return ref
}

func StaticEmoteCDNURL(raw string) (cleanURL, id string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil {
		return "", "", false
	}
	if strings.ToLower(parsed.Scheme) != "https" || strings.ToLower(parsed.Hostname()) != "static-cdn.jtvnw.net" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	if len(parts) < 3 || parts[0] != "emoticons" || parts[1] != "v2" {
		return "", "", false
	}
	unescapedID, err := url.PathUnescape(parts[2])
	if err != nil {
		return "", "", false
	}
	id = strings.TrimSpace(unescapedID)
	if id == "" || strings.ContainsAny(id, `/\`) {
		return "", "", false
	}
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String(), id, true
}
