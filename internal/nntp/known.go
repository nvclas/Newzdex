package nntp

import "strings"

// knownGroups are common groups for files. Some providers do not hand out a list of
// their groups but do answer for each single one, so the search asks for these.
var knownGroups = strings.Fields(`
	alt.binaries.test alt.binaries.boneless alt.binaries.misc alt.binaries.multimedia alt.binaries.big alt.binaries.etc
	alt.binaries.ath alt.binaries.b4e alt.binaries.bloaf alt.binaries.brg alt.binaries.cats alt.binaries.cavebox
	alt.binaries.cbt alt.binaries.cbts alt.binaries.chello alt.binaries.cores alt.binaries.dc alt.binaries.dgma
	alt.binaries.downunder alt.binaries.flowed alt.binaries.frogs alt.binaries.ftn alt.binaries.ghosts
	alt.binaries.highspeed alt.binaries.holiday alt.binaries.hou alt.binaries.hunters alt.binaries.ijsklontje
	alt.binaries.inner-sanctum alt.binaries.kenpsx alt.binaries.l2g alt.binaries.lou alt.binaries.mojo alt.binaries.mom
	alt.binaries.newznzb.alpha alt.binaries.newznzb.bravo alt.binaries.newznzb.charlie alt.binaries.newznzb.delta
	alt.binaries.nl alt.binaries.series.tv.french alt.binaries.szn alt.binaries.town alt.binaries.triballs
	alt.binaries.tun alt.binaries.u-4all alt.binaries.usenet alt.binaries.usenet2day alt.binaries.uzenet
	alt.binaries.worms alt.binaries.x

	alt.binaries.linux alt.binaries.linux.iso alt.binaries.cd.image alt.binaries.cd.image.linux alt.binaries.mac
	alt.binaries.mac.applications alt.binaries.freeware alt.binaries.fonts alt.binaries.clip-art

	alt.binaries.documentaries alt.binaries.documentaries.french alt.binaries.multimedia.documentaries
	alt.binaries.german.movies alt.binaries.hdtv alt.binaries.hdtv.german alt.binaries.hdtv.french
	alt.binaries.hdtv.x264 alt.binaries.hdtv.repost alt.binaries.x264 alt.binaries.wmvhd alt.binaries.uhd
	alt.binaries.blu-ray alt.binaries.blu-ray.subtitles alt.binaries.dvd alt.binaries.dvd-r alt.binaries.dvd.movies
	alt.binaries.movies alt.binaries.movies.divx alt.binaries.movies.xvid alt.binaries.movies.french
	alt.binaries.multimedia.classic-films alt.binaries.multimedia.cartoons alt.binaries.multimedia.disney
	alt.binaries.multimedia.anime alt.binaries.multimedia.anime.highspeed alt.binaries.multimedia.anime.repost
	alt.binaries.anime alt.binaries.multimedia.sitcoms alt.binaries.multimedia.tv alt.binaries.multimedia.comedy.british
	alt.binaries.teevee alt.binaries.tv alt.binaries.tv.deutsch alt.binaries.tv.swedish alt.binaries.tv.us-sitcoms
	alt.binaries.tvseries alt.binaries.classic.tv.shows alt.binaries.british.drama alt.binaries.drwho
	alt.binaries.startrek alt.binaries.starwars alt.binaries.pro-wrestling alt.binaries.mma alt.binaries.sports

	alt.binaries.music alt.binaries.music.flac alt.binaries.mp3 alt.binaries.mp3.audiobooks alt.binaries.mp3.full_albums
	alt.binaries.sounds.lossless alt.binaries.sounds.lossless.classical alt.binaries.sounds.lossless.country
	alt.binaries.sounds.flac alt.binaries.sounds.flac.jazz alt.binaries.sounds.mp3 alt.binaries.sounds.mp3.1960s
	alt.binaries.sounds.mp3.1970s alt.binaries.sounds.mp3.1980s alt.binaries.sounds.mp3.1990s
	alt.binaries.sounds.mp3.2000s alt.binaries.sounds.mp3.classical alt.binaries.sounds.mp3.complete_cd
	alt.binaries.sounds.mp3.country alt.binaries.sounds.mp3.dance alt.binaries.sounds.mp3.electronic
	alt.binaries.sounds.mp3.german.hoerspiele alt.binaries.sounds.mp3.heavy-metal alt.binaries.sounds.mp3.jazz
	alt.binaries.sounds.mp3.pop alt.binaries.sounds.mp3.rap-hiphop alt.binaries.sounds.mp3.reggae
	alt.binaries.sounds.mp3.rock alt.binaries.sounds.mp3.spoken-word alt.binaries.sounds.audiobooks
	alt.binaries.sound.audiobooks alt.binaries.sounds.radio.bbc alt.binaries.sounds.radio.british
	alt.binaries.sounds.jpop alt.binaries.audiobooks alt.binaries.audio.books

	alt.binaries.e-book alt.binaries.e-book.flood alt.binaries.e-book.german alt.binaries.e-book.magazines
	alt.binaries.e-book.technical alt.binaries.ebook alt.binaries.ebook.german alt.binaries.ebook.magazines
	alt.binaries.magazine alt.binaries.comics alt.binaries.comics.dcp alt.binaries.comics.british
	alt.binaries.pictures.comics.complete alt.binaries.pictures.comics.dcp alt.binaries.pictures.comics.reposts
	alt.binaries.pictures.wallpaper alt.binaries.pictures.astro alt.binaries.world-languages

	alt.binaries.games alt.binaries.games.nintendods alt.binaries.games.wii alt.binaries.games.xbox360
	alt.binaries.games.playstation4 alt.binaries.console.ps3 alt.binaries.nintendo.ds alt.binaries.sony.psp
	alt.binaries.wii
`)

const askedGroups = 60 // at most, each takes one trip to the server

// ask looks for text among the known groups and as a complete name.
func (c *Client) ask(text string) ([]GroupInfo, error) {
	groups, asked := []GroupInfo{}, 0
	for _, name := range append([]string{text}, knownGroups...) {
		full := name == text && strings.Contains(name, ".")
		if !full && (name == text || !strings.Contains(name, strings.ToLower(text))) || asked == askedGroups {
			continue
		}
		asked++
		first, last, err := c.Group(name)
		if err != nil && !isStatus(err) {
			return groups, err
		}
		// Some servers claim to have every group, but then it is empty
		if err == nil && last > first && !contains(groups, name) {
			groups = append(groups, GroupInfo{name, last - first + 1})
		}
	}
	return groups, nil
}

func contains(groups []GroupInfo, name string) bool {
	for _, g := range groups {
		if g.Name == name {
			return true
		}
	}
	return false
}
