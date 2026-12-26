package api

import (
	"database/sql"
	"log"
	"net/http"
	"slices"
	"sort"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
)

type artistOverride struct {
	libraryID    string
	name         string
	picture      string
	fullName     string
	refPicture   string
	header       string
	headerHidden bool
}

type albumOverride struct {
	libraryID   string
	edited      bool
	title       string
	releaseDate string
	recordType  string
	cover       string
	artists     []string
	from        []string
	hidden      bool
	versionOf   string
	mainGone    bool
}

type trackOverride struct {
	title           string
	trackNo, discNo int
}

type trackCredits struct {
	explicit *bool
	artists  []string
}

type overlay struct {
	artists map[string]artistOverride
	albums  map[string]albumOverride
	tracks  map[string]trackOverride
	credits map[string]trackCredits
	home    map[string]string
	spotify map[string]spotifyCard
}

func distinct(ids []string) []string {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s *Server) loadOverlay(artistIDs, albumIDs, trackIDs []string) *overlay {
	trackIDs = distinct(trackIDs)
	o := &overlay{
		artists: map[string]artistOverride{},
		albums:  map[string]albumOverride{},
		tracks:  map[string]trackOverride{},
		credits: map[string]trackCredits{},
		home:    map[string]string{},
	}

	var local []string
	for _, id := range trackIDs {
		if isLocalID(id) {
			local = append(local, id)
		}
	}
	if len(local) > 0 {
		if rows, err := s.DB.Query(
			`SELECT t.deezer_id, a.deezer_id FROM tracks t JOIN albums a ON a.id = t.album_id WHERE t.deezer_id = ANY($1)`,
			pq.Array(local)); err == nil {
			for rows.Next() {
				var track, album string
				if rows.Scan(&track, &album) == nil {
					o.home[track] = album
					albumIDs = append(albumIDs, album)
				}
			}
			closeRows("overlay: track albums", rows)
		} else {
			log.Printf("overlay: track albums: %v", err)
		}
	}

	if rows, err := s.DB.Query(
		`SELECT deezer_id, id, edited, title, coalesce(to_char(released_at, 'YYYY-MM-DD'), ''), coalesce(record_type, ''),
		        cover_custom, cover_key, artist_ids, credits_from, hidden OR draft, coalesce(version_of, ''),
		        coalesce(version_of, '') LIKE 'k%'
		        AND NOT EXISTS (SELECT 1 FROM albums m WHERE m.deezer_id = a.version_of AND NOT m.draft)
		   FROM albums a WHERE deezer_id = ANY($1)`,
		pq.Array(distinct(albumIDs))); err == nil {
		for rows.Next() {
			var dz string
			var ov albumOverride
			var custom bool
			var cover sql.NullString
			if rows.Scan(&dz, &ov.libraryID, &ov.edited, &ov.title, &ov.releaseDate, &ov.recordType, &custom, &cover,
				pq.Array(&ov.artists), pq.Array(&ov.from), &ov.hidden, &ov.versionOf, &ov.mainGone) != nil {
				continue
			}
			if custom && cover.Valid {
				ov.cover = "/media/" + cover.String
			}
			o.albums[dz] = ov
			artistIDs = append(artistIDs, ov.artists...)
		}
		closeRows("overlay: albums", rows)
	} else {
		log.Printf("overlay: albums: %v", err)
	}

	if rows, err := s.DB.Query(
		`SELECT deezer_id, title, track_no, disc_no FROM tracks WHERE edited AND deezer_id = ANY($1)
		 UNION ALL
		 SELECT deezer_id, title, track_no, disc_no FROM track_edits WHERE deezer_id = ANY($1)`, pq.Array(trackIDs)); err == nil {
		for rows.Next() {
			var dz string
			var ov trackOverride
			var trackNo, discNo sql.NullInt64
			if rows.Scan(&dz, &ov.title, &trackNo, &discNo) == nil {
				ov.trackNo, ov.discNo = int(trackNo.Int64), int(discNo.Int64)
				o.tracks[dz] = ov
			}
		}
		closeRows("overlay: track edits", rows)
	} else {
		log.Printf("overlay: track edits: %v", err)
	}

	if rows, err := s.DB.Query(
		`SELECT deezer_id, explicit, artist_ids FROM track_overrides WHERE deezer_id = ANY($1)`, pq.Array(trackIDs)); err == nil {
		for rows.Next() {
			var dz string
			var explicit sql.NullBool
			var tc trackCredits
			if rows.Scan(&dz, &explicit, pq.Array(&tc.artists)) != nil {
				continue
			}
			if explicit.Valid {
				tc.explicit = &explicit.Bool
			}
			o.credits[dz] = tc
			artistIDs = append(artistIDs, tc.artists...)
		}
		closeRows("overlay: track credits", rows)
	} else {
		log.Printf("overlay: track credits: %v", err)
	}

	artistIDs = distinct(artistIDs)
	if rows, err := s.DB.Query(
		`SELECT deezer_id, id, edited, name, picture_custom, picture_key, coalesce(picture_url, ''), coalesce(header_key, ''), header_hidden
		   FROM artists WHERE deezer_id = ANY($1)`,
		pq.Array(artistIDs)); err == nil {
		for rows.Next() {
			var dz, id, name, deezerPicture, header string
			var edited, custom, headerHidden bool
			var pic sql.NullString
			if rows.Scan(&dz, &id, &edited, &name, &custom, &pic, &deezerPicture, &header, &headerHidden) != nil {
				continue
			}
			ov := artistOverride{libraryID: id, fullName: name, refPicture: deezerPicture, headerHidden: headerHidden}
			if header != "" {
				ov.header = "/media/" + header
			}
			if edited {
				ov.name = name
			}
			if pic.Valid {
				ov.refPicture = "/media/" + pic.String
				if custom {
					ov.picture = ov.refPicture
				}
			}
			o.artists[dz] = ov
		}
		closeRows("overlay: artists", rows)
	} else {
		log.Printf("overlay: artists: %v", err)
	}
	o.spotify = s.spotifyCards(artistIDs)
	return o
}

func (o *overlay) artist(a *deezer.Artist) {
	card := o.spotify[a.ID]
	if card.avatar != "" {
		a.PictureURL = card.avatar
	}
	a.HeaderURL = card.header
	ov, ok := o.artists[a.ID]
	if !ok {
		return
	}
	a.LibraryID = ov.libraryID
	if ov.name != "" {
		a.Name = ov.name
	}
	if ov.picture != "" {
		a.PictureURL = ov.picture
	}
	switch {
	case ov.headerHidden:
		a.HeaderURL = ""
	case ov.header != "":
		a.HeaderURL = ov.header
	}
}

func (o *overlay) refs(refs []deezer.ArtistRef) {
	for i := range refs {
		if avatar := o.spotify[refs[i].ID].avatar; avatar != "" {
			refs[i].PictureURL = avatar
		}
		if ov, ok := o.artists[refs[i].ID]; ok {
			if ov.name != "" {
				refs[i].Name = ov.name
			}
			if ov.picture != "" {
				refs[i].PictureURL = ov.picture
			}
		}
	}
}

func (o *overlay) creditRefs(ids []string, known []deezer.ArtistRef) []deezer.ArtistRef {
	out := make([]deezer.ArtistRef, 0, len(ids))
	for _, id := range ids {
		ref := deezer.ArtistRef{ID: id}
		if i := slices.IndexFunc(known, func(k deezer.ArtistRef) bool { return k.ID == id }); i >= 0 {
			ref = known[i]
		}
		if avatar := o.spotify[id].avatar; avatar != "" {
			ref.PictureURL = avatar
		}
		if ov, ok := o.artists[id]; ok {
			if ref.Name == "" {
				ref.Name = ov.fullName
			}
			if ref.PictureURL == "" {
				ref.PictureURL = ov.refPicture
			}
		}
		out = append(out, ref)
	}
	return out
}

func (s *Server) storedArtistPicture(id string) string {
	o := s.loadOverlay([]string{id}, nil, nil)
	refs := o.creditRefs([]string{id}, nil)
	o.refs(refs)
	return refs[0].PictureURL
}

func replaceCredits(cur, from, to []string) []string {
	removed := slices.DeleteFunc(slices.Clone(from), func(id string) bool { return slices.Contains(to, id) })
	added := slices.DeleteFunc(slices.Clone(to), func(id string) bool { return slices.Contains(from, id) })
	var out []string
	replaced := false
	for _, id := range cur {
		if slices.Contains(removed, id) {
			if !replaced {
				out = append(out, added...)
				replaced = true
			}
			continue
		}
		out = append(out, id)
	}
	if !replaced {
		return nil
	}
	seen := map[string]bool{}
	out = slices.DeleteFunc(out, func(id string) bool {
		dup := seen[id]
		seen[id] = true
		return dup
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

func trackRefs(t *deezer.Track) []deezer.ArtistRef {
	if len(t.Contributors) > 0 {
		return t.Contributors
	}
	return []deezer.ArtistRef{{ID: t.ArtistID, Name: t.Artist}}
}

func albumRefs(a *deezer.Album) []deezer.ArtistRef {
	if len(a.Contributors) > 0 {
		return a.Contributors
	}
	return []deezer.ArtistRef{{ID: a.ArtistID, Name: a.ArtistName}}
}

func refIDs(refs []deezer.ArtistRef) []string {
	ids := make([]string, len(refs))
	for i, r := range refs {
		ids[i] = r.ID
	}
	return ids
}

func (o *overlay) album(a *deezer.Album) {
	ov, ok := o.albums[a.ID]
	if ok && len(ov.artists) > 0 {
		refs := o.creditRefs(ov.artists, albumRefs(a))
		a.Contributors, a.ArtistID, a.ArtistName = refs, refs[0].ID, refs[0].Name
	}
	if aov, found := o.artists[a.ArtistID]; found && aov.name != "" {
		a.ArtistName = aov.name
	}
	o.refs(a.Contributors)
	if !ok {
		return
	}
	a.LibraryID = ov.libraryID
	a.Hidden = ov.hidden
	a.VersionOf, a.MainGone = ov.versionOf, ov.mainGone
	if ov.edited {
		a.Title = ov.title
		a.ReleaseDate = ov.releaseDate
		if ov.recordType != "" {
			a.RecordType = ov.recordType
		}
	}
	if ov.cover != "" {
		a.CoverURL = ov.cover
	}
}

func (o *overlay) track(t *deezer.Track) {
	tc := o.credits[t.ID]
	if tc.explicit != nil {
		t.Explicit = *tc.explicit
	}
	al, hasAlbum := o.albums[t.AlbumID]
	ids := tc.artists
	if home, ok := o.home[t.ID]; ok && len(ids) == 0 {
		ids = o.albums[home].artists
	} else if len(ids) == 0 && hasAlbum && len(al.artists) > 0 && !isLocalID(t.AlbumID) {
		ids = replaceCredits(refIDs(trackRefs(t)), al.from, al.artists)
	}
	if len(ids) > 0 {
		refs := o.creditRefs(ids, trackRefs(t))
		t.Contributors, t.ArtistID, t.Artist = refs, refs[0].ID, refs[0].Name
	}
	if ov, ok := o.tracks[t.ID]; ok {
		t.Title = ov.title
		if ov.trackNo > 0 {
			t.TrackNo = ov.trackNo
		}
		if ov.discNo > 0 {
			t.DiscNo = ov.discNo
		}
	}
	if ov, ok := o.artists[t.ArtistID]; ok && ov.name != "" {
		t.Artist = ov.name
	}
	o.refs(t.Contributors)
	if hasAlbum {
		t.Hidden = al.hidden
		if al.edited {
			t.Album = al.title
		}
		if al.cover != "" {
			t.CoverURL = al.cover
		}
	}
}

func (s *Server) overlayFor(artists []*deezer.Artist, albums []*deezer.Album, tracks []deezer.Track) {
	s.followReissues(tracks)
	var artistIDs, albumIDs, trackIDs []string
	for _, a := range artists {
		artistIDs = append(artistIDs, a.ID)
	}
	for _, a := range albums {
		albumIDs = append(albumIDs, a.ID)
		artistIDs = append(artistIDs, a.ArtistID)
		for _, c := range a.Contributors {
			artistIDs = append(artistIDs, c.ID)
		}
	}
	for _, t := range tracks {
		trackIDs = append(trackIDs, t.ID)
		albumIDs = append(albumIDs, t.AlbumID)
		artistIDs = append(artistIDs, t.ArtistID)
		for _, c := range t.Contributors {
			artistIDs = append(artistIDs, c.ID)
		}
	}
	o := s.loadOverlay(artistIDs, albumIDs, trackIDs)
	for _, a := range artists {
		o.artist(a)
	}
	for _, a := range albums {
		o.album(a)
	}
	for i := range tracks {
		o.track(&tracks[i])
	}
}

func (s *Server) creditedDiscography(artistID string, albums []deezer.Album) []deezer.Album {
	ids := make([]string, len(albums))
	for i, a := range albums {
		ids[i] = a.ID
	}
	rows, err := s.DB.Query(
		`SELECT e.album_id, a.artist_ids
		   FROM discography_extras e LEFT JOIN albums a ON a.deezer_id = e.album_id
		  WHERE e.artist_id = $1 AND e.album_id <> ALL($2)
		 UNION ALL
		 SELECT deezer_id, artist_ids FROM albums
		  WHERE artist_ids IS NOT NULL AND (artist_ids @> ARRAY[$1] OR deezer_id = ANY($2))`,
		artistID, pq.Array(ids))
	if err != nil {
		log.Printf("credited discography of %s: %v", artistID, err)
		return uniqueAlbums(albums)
	}
	moved := map[string]bool{}
	var add []string
	for rows.Next() {
		var dz string
		var credited []string
		if rows.Scan(&dz, pq.Array(&credited)) != nil {
			continue
		}
		switch {
		case credited != nil && !slices.Contains(credited, artistID):
			moved[dz] = true
		case !slices.Contains(ids, dz) && !slices.Contains(add, dz):
			add = append(add, dz)
		}
	}
	closeRows("credited discography of "+artistID, rows)
	if len(moved) == 0 && len(add) == 0 {
		return uniqueAlbums(albums)
	}
	out := slices.DeleteFunc(albums, func(a deezer.Album) bool { return moved[a.ID] })
	var own []string
	for _, dz := range add {
		if isLocalID(dz) {
			own = append(own, dz)
		} else if a, err := s.Deezer.GetAlbum(dz); err == nil {
			out = append(out, *a)
		}
	}
	if cards, err := s.localAlbumCards(own); err == nil {
		out = append(out, cards...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReleaseDate > out[j].ReleaseDate })
	return uniqueAlbums(out)
}

func uniqueAlbums(albums []deezer.Album) []deezer.Album {
	seen := make(map[string]bool, len(albums))
	return slices.DeleteFunc(albums, func(a deezer.Album) bool {
		if seen[a.ID] {
			return true
		}
		seen[a.ID] = true
		return false
	})
}

func showHidden(r *http.Request) bool {
	admin, _ := r.Context().Value(isAdminCtxKey).(bool)
	return admin && r.Header.Get("X-Admin-Mode") == "1"
}

func visibleDiscography(r *http.Request, albums []deezer.Album) []deezer.Album {
	listed := make(map[string]bool, len(albums))
	for _, a := range albums {
		listed[a.ID] = true
	}
	for i := range albums {
		if main := albums[i].VersionOf; validDeezerID(main) && !listed[main] {
			albums[i].MainGone = true
		}
	}
	return visibleAlbums(r, albums)
}

func visibleAlbums(r *http.Request, albums []deezer.Album) []deezer.Album {
	show := showHidden(r)
	return slices.DeleteFunc(albums, func(a deezer.Album) bool {
		return a.VersionOf != "" && !a.MainGone || a.Hidden && !show
	})
}

func visibleTracks(r *http.Request, tracks []deezer.Track) []deezer.Track {
	if showHidden(r) {
		return tracks
	}
	return slices.DeleteFunc(tracks, func(t deezer.Track) bool { return t.Hidden })
}
