// Demo news server, for trying out the indexer without Usenet access.
//
//	go run ./tools/demo-newsserver
//
// Address localhost, port 1119, no TLS, user "user", password "secret".
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"strings"
	"time"

	"newzdex/internal/fakes"
)

func main() {
	listen := flag.String("listen", ":1119", "address")
	flag.Parse()
	server, err := fakes.NewNewsServer(*listen)
	if err != nil {
		log.Fatal(err)
	}
	const linux, media = "alt.binaries.linux.iso", "alt.binaries.free.media"
	hour := time.Hour

	// the film lies uncompressed in the first volume, as usual, so runtime and audio
	// tracks can be seen in the first article already
	film := func(name string, seconds, width, height int, languages ...string) []byte {
		return fakes.StoredRAR(fakes.Content{Name: name + ".mkv", Data: fakes.MKV(seconds, width, height, languages...)})
	}
	add := func(group, title, name string, volumes, parts int, age time.Duration, first []byte, nfo string) {
		files := fakes.Volumes(name, volumes)
		posts := fakes.Upload(title, append(files, name+".par2", name+".vol0+8.par2", name+".nfo"), parts, age)
		fakes.Fill(posts, files[0], first)
		server.Add(group, fakes.Fill(posts, name+".nfo", []byte(nfo))...)
	}

	// From oldest to newest, as in a real group
	server.Add(media, fakes.Upload("Projekt Gutenberg - Effi Briest", []string{"effi_briest.epub"}, 2, 130*hour)...)
	server.Add(media, fakes.Upload("LibriVox - Grimms Märchen", chapters(12), 24, 80*hour)...)
	add(media, "", "Big.Buck.Bunny.2008.1080p.BluRay.AC3.x264-DEMO", 6, 330, 52*hour, film("bbb", 596, 1920, 1080, "eng"),
		"Release: Big.Buck.Bunny.2008.1080p.BluRay.AC3.x264-DEMO\r\nRuntime: 10 min\r\nhttps://www.imdb.com/title/tt1254207/\r\nhttps://www.themoviedb.org/movie/10378\r\n")
	server.Add(media, fakes.Upload("Freifunk Doku S01E03 720p", fakes.Volumes("freifunk.s01e03", 4), 260, 30*hour)[300:]...)
	add(media, "", "Freifunk.Doku.S01E04.German.720p.WEB.h264-DEMO", 3, 260, 28*hour, film("episode4", 2640, 1280, 720, "ger"), "Sprache: Deutsch\r\n")
	add(media, "", "Tears.of.Steel.2012.German.DL.1080p.WEB-DL.H.264-DEMO", 5, 300, 26*hour, film("tos", 734, 1920, 800, "ger", "eng"), "https://www.imdb.com/title/tt2285752/\r\n")

	// Nothing but random names: the real name is in the PAR2 file
	const hidden, sintel = "e7b1c94fd0a3582c6b1f", "Sintel.2010.2160p.WEB-DL.HDR.H.265-DEMO"
	first := film("sintel", 888, 3840, 1634, "eng")
	secret := fakes.Upload("", append(fakes.Volumes(hidden, 14), hidden+".par2", hidden+".vol0+16.par2"), 380, 9*hour)
	fakes.Fill(secret, hidden+".part1.rar", first)
	var protected []fakes.Content
	for i, name := range fakes.Volumes(sintel, 14) {
		protected = append(protected, fakes.Content{Name: name, Data: append([]byte{byte(i)}, first...)})
	}
	server.Add(media, fakes.Fill(secret, hidden+".par2", fakes.PAR2(protected...))...)

	// Forgeries, all by the same poster
	fake := func(name string, age time.Duration, content []byte) {
		posts := fakes.Fill(fakes.Upload(name, fakes.Volumes(strings.ReplaceAll(strings.ToLower(name), " ", "."), 5), 200, age), strings.ReplaceAll(strings.ToLower(name), " ", ".")+".part1.rar", content)
		for i := range posts {
			posts[i].Poster = "Best Film Service <service@example.net>"
		}
		server.Add(media, posts...)
	}
	fake("Cosmos Laundromat 2015 2160p", 8*hour, film("cosmos", 730, 640, 360, "eng"))
	fake("Spring 2019 1080p", 7*hour, fakes.StoredRAR(fakes.Content{Name: "spring.rar", Data: fakes.RAR(true, "spring.mkv")}, fakes.Content{Name: "Get password.url", Data: []byte("[InternetShortcut]")}))
	fake("Caminandes 2016 1080p", 6*hour, fakes.RAR(false, "Caminandes.1080p.mkv.exe"))
	server.Add(media, fakes.Upload("", []string{"Elephants Dream 1080p.mkv.exe"}, 40, 8*hour)...)

	server.Add(linux, fakes.Upload("", append(fakes.Volumes("debian-12.9.0-amd64-netinst", 5), "debian-12.9.0-amd64-netinst.vol0+4.par2"), 160, 90*hour)...)
	server.Add(linux, fakes.Upload("Fedora Workstation Live x86_64", fakes.Volumes("fedora-live", 9), 280, 50*hour)...)
	server.Add(linux, fakes.Upload("", fakes.Volumes("ubuntu-24.04.1-desktop-amd64", 24), 300, 20*hour)...)
	server.Add(linux, fakes.Upload("openSUSE Tumbleweed DVD", fakes.Volumes("tumbleweed", 8), 300, 5*hour)[1100:]...)
	server.Add(linux, fakes.Upload("", []string{"archlinux-x86_64.par2", "archlinux-x86_64.vol0+1.par2"}, 20, 4*hour)...)
	locked := map[string][]byte{"openbsd-7.6-amd64.rar": fakes.RAR(true, "install76.iso")}
	server.Add(linux, fakes.UploadData("", locked, []string{"openbsd-7.6-amd64.rar"}, 1000)...)
	server.Add(linux, fakes.Upload("", append(fakes.Volumes("alpine-3.21-standard-x86_64", 3), "alpine-3.21.nfo"), 60, hour)...)
	for range 4000 { // Junk, which is the majority in real groups
		server.Add(linux, fakes.Post{Age: 3 * hour, Subject: fmt.Sprintf(`"%016x%016x" yEnc (%d/90)`, rand.Uint64(), rand.Uint64(), 1+rand.IntN(90))})
	}
	log.Printf("Demo news server is running on port %d", server.Port())
	select {}
}

func chapters(count int) (files []string) {
	for i := 1; i <= count; i++ {
		files = append(files, fmt.Sprintf("%02d - Kapitel %d.mp3", i, i))
	}
	return files
}
