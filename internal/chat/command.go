// SPDX-License-Identifier: Apache-2.0
package chat

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/framy/internal/catalog"
	"github.com/asterfield-dev/framy/internal/db"
	"github.com/asterfield-dev/framy/internal/fx"
	"github.com/asterfield-dev/framy/internal/jobs"
	"github.com/asterfield-dev/framy/internal/keys"
	"github.com/asterfield-dev/framy/internal/media"
	"github.com/asterfield-dev/framy/internal/price"
	"github.com/asterfield-dev/framy/internal/storage"
)

// maxPrompt is the longest prompt taken, in characters, as on the site.
const maxPrompt = 32000

// Notes a preview can carry about what was taken: i18n keys.
const (
	// noteAlbumOne and noteAlbumPart: framy saw only one or some photos of
	// the album, since it is not an admin of the group.
	noteAlbumOne  = "album.not_admin"
	noteAlbumPart = "run.album_part"
	// noteCut: the album had more photos than the model takes.
	noteCut = "run.cut"
	// noteClipCut: the clip was longer than the run takes, and its start
	// was taken.
	noteClipCut = "edit.cut"
)

// Albums is the bot's album cache: *bot.Bot. Album waits for the rest of an
// album and returns what the bot saw of it; SeesEveryMessage tells whether
// that is the whole album, which it is when framy is an admin of the group.
// A nil Albums sees only the photo that was answered.
type Albums interface {
	Album(ctx context.Context, chatID int64, mediaGroupID string, quiet, max time.Duration) ([]db.AlbumItem, error)
	SeesEveryMessage(ctx context.Context, chatID int64) (bool, error)
}

// How long an album is waited for: until no photo of it came for albumQuiet,
// at most albumMax (docs/design.md, Albums).
const (
	albumQuiet = 1500 * time.Millisecond
	albumMax   = 5 * time.Second
)

// SetAlbums gives the flow the album cache. It is set before the bot starts.
func (f *Flow) SetAlbums(a Albums) { f.albums = a }

// photo is a file a run takes, as Telegram has it.
type photo struct {
	fileID   string
	size     int64
	w, h     int
	document bool
}

// clip is a video a run edits, as Telegram has it: a video, a GIF, a round
// video or a video document.
type clip struct {
	fileID string
	size   int64
}

// found is what a command message points at: photos or a clip.
type found struct {
	photos []photo
	// group is the media_group_id of the message the photo came from.
	group string
	clip  *clip
}

// sourcesOf reads what the command works on: the photo it is the caption
// of, or the message it replies to. A reply to text, or to nothing, makes an
// image from scratch.
func sourcesOf(m *tg.Message) found {
	if s, ok := mediaOf(m.Photo, m.Document, m.Animation, m.Video, m.VideoNote); ok {
		s.group = m.MediaGroupID
		return s
	}
	if r := m.ReplyToMessage; r != nil {
		if s, ok := mediaOf(r.Photo, r.Document, r.Animation, r.Video, r.VideoNote); ok {
			// A reply to one picture of a bot's album is about that picture:
			// no bot gets another bot's messages, nor its own, so the album
			// is never noted to be taken whole.
			if !fromBot(r) {
				s.group = r.MediaGroupID
			}
			return s
		}
		return found{}
	}
	if r := m.ExternalReply; r != nil {
		if s, ok := mediaOf(r.Photo, r.Document, r.Animation, r.Video, r.VideoNote); ok {
			return s
		}
	}
	return found{}
}

// Telegram names a bot as the sender of a person's message in a group when
// it hides who sent it: GroupAnonymousBot for an anonymous admin, and
// Channel_Bot for a message sent on behalf of a channel. framy gets those
// messages as anyone's, and notes their albums.
const (
	groupAnonymousBot = 1087968824
	channelBot        = 136817688
)

// fromBot tells whether a bot sent m: no bot gets such a message, another
// bot's or its own.
func fromBot(m *tg.Message) bool {
	return m.From != nil && m.From.IsBot && m.From.ID != groupAnonymousBot && m.From.ID != channelBot
}

// mediaOf is the picture or the clip among a message's attachments. An
// animation comes with a document as well, and is looked at first.
func mediaOf(photos []tg.Photo, doc *tg.Document, an *tg.Animation, video *tg.Video, note *tg.VideoNote) (found, bool) {
	switch {
	case an != nil:
		return found{clip: &clip{fileID: an.FileID, size: an.FileSize}}, true
	case video != nil:
		return found{clip: &clip{fileID: video.FileID, size: video.FileSize}}, true
	case note != nil:
		return found{clip: &clip{fileID: note.FileID, size: note.FileSize}}, true
	case len(photos) > 0:
		// Telegram lists the sizes from the smallest up.
		p := photos[len(photos)-1]
		return found{photos: []photo{{fileID: p.FileID, size: p.FileSize, w: p.Width, h: p.Height}}}, true
	case doc != nil && strings.HasPrefix(doc.MimeType, "image/"):
		return found{photos: []photo{{fileID: doc.FileID, size: doc.FileSize, document: true}}}, true
	case doc != nil && strings.HasPrefix(doc.MimeType, "video/"):
		return found{clip: &clip{fileID: doc.FileID, size: doc.FileSize}}, true
	}
	return found{}, false
}

// dedupeKey makes a replayed update start nothing: the chat and the command
// message are the same in every copy of the update. An ephemeral command has
// no message id, and Telegram gives its ephemeral id to another message once
// it is gone, so the date goes with it.
func dedupeKey(stack string, m *tg.Message) string {
	chat := "tg:" + strconv.FormatInt(m.Chat.ID, 10) + ":"
	if ephemeralCommand(m) {
		return stackKey(stack, chat+"e"+strconv.FormatInt(m.EphemeralMessageID, 10)+":"+strconv.FormatInt(m.Date, 10))
	}
	return stackKey(stack, chat+strconv.FormatInt(m.MessageID, 10))
}

// stackKey is a Telegram dedupe key on stack (docs/design.md, Stacks): two
// bots count their message ids apart, and one person's DM with each has the
// same chat id. A stack other than production puts its name after "tg:";
// production keeps the keys it always made.
func stackKey(stack, key string) string {
	if stack == "" {
		return key
	}
	return "tg:" + stack + ":" + strings.TrimPrefix(key, "tg:")
}

// ephemeralCommand: the command is an ephemeral message, which only framy
// and its sender see.
func ephemeralCommand(m *tg.Message) bool { return m.MessageID == 0 && m.EphemeralMessageID != 0 }

// cutPrompt keeps the first maxPrompt characters.
func cutPrompt(s string) string {
	if utf8.RuneCountInString(s) <= maxPrompt {
		return s
	}
	return string([]rune(s)[:maxPrompt])
}

// payKey: the draft is placed on a key of the person's (onKey). framy pays
// for no run; a draft not placed yet has no payer.
const payKey = "key"

// maxPhotos is the most photos a command takes: a Telegram album holds at
// most 10.
const maxPhotos = 10

// draft is a job made from a command, before its preview is sent.
type draft struct {
	id       int64
	pay      string
	model    catalog.Model
	offer    catalog.Offer
	estimate price.Estimate
	quote    fx.Quote
	settings map[string]any
	paths    []string
	// images are the sizes of the photos the run takes, which price it.
	images []price.Image
	taken  int
	album  int
	note   string
	// clip: the run edits a clip, source as Telegram has it. keptSeconds is
	// the clip as kept, and clipSeconds the whole of it.
	clip        bool
	source      clip
	keptSeconds float64
	clipSeconds float64
	// many: the run's results may be several (severalResults), so the card
	// offers n.
	many bool
}

// video tells whether the run makes a video.
func (d draft) video() bool { return d.offer.Kind == catalog.Video }

func (f *Flow) command(ctx context.Context, m *tg.Message, command, prompt string) error {
	if handled, err := f.keyInCommand(ctx, m, prompt); handled {
		return err
	}
	lang := f.langOf(ctx, m)
	edit, motion := command == CommandVideo, command == commandMotion
	if prompt == "" {
		if edit {
			return f.reply(ctx, m, t(lang, "edit.empty"))
		}
		return f.reply(ctx, m, t(lang, "run.empty"))
	}
	key := dedupeKey(f.cfg.Stack, m)
	release, ok := f.claim(key)
	if !ok {
		return nil
	}
	defer release()
	if _, seen, err := f.cfg.Store.JobByKey(ctx, key); err != nil {
		return err
	} else if seen {
		return nil
	}
	src := sourcesOf(m)
	switch {
	case edit && src.clip == nil && len(src.photos) > 0:
		return f.reply(ctx, m, t(lang, "edit.photo"))
	case edit && src.clip == nil:
		return f.reply(ctx, m, t(lang, "edit.no_video"))
	case !edit && src.clip != nil:
		return f.reply(ctx, m, t(lang, "run.video_edit"))
	}
	thread := threadOf(m)
	// A run a reply started sends no chat action: the chat would see framy
	// sending a picture that only one person gets. The action is a nicety:
	// a chat Telegram asked to wait for goes without it rather than holding
	// the command up.
	if !isQuiet(ctx) {
		if err := f.cfg.Telegram.SendChatAction(noWait(ctx), m.Chat.ID, thread, chatAction(edit || motion)); err != nil {
			f.log.Debug("chat action not sent", "chat", m.Chat.ID, "error", err)
		}
	}
	dir, done, err := f.cfg.Work.Dir("chat")
	if err != nil {
		return f.fail(ctx, m, lang, err)
	}
	defer done()

	var (
		d       draft
		refused refusal
	)
	switch {
	case edit:
		d, refused, err = f.draftVideo(ctx, m, *src.clip, cutPrompt(prompt), key, dir)
	case motion:
		d, refused, err = f.draftMotion(ctx, m, src, cutPrompt(prompt), key, dir)
	default:
		d, refused, err = f.draft(ctx, m, src, cutPrompt(prompt), key, dir)
	}
	if err != nil {
		return f.fail(ctx, m, lang, err)
	}
	if refused.text != "" {
		return f.replyWith(ctx, m, refused.text, f.refusalKeyboard(lang, m.Chat.Type == "private", refused))
	}
	if d.id == 0 {
		// The same command came again while its draft was being made.
		return nil
	}
	d.many = m.Chat.Type == "private"
	preview, ephemeral, err := f.sendPreview(ctx, m, d, prompt, lang, dir, "", foldAll)
	if err != nil {
		f.cancel(ctx, d.id)
		return f.fail(ctx, m, lang, err)
	}
	run := db.ChatRun{
		JobID: d.id, ChatID: m.Chat.ID, ThreadID: thread, CommandMessageID: m.MessageID,
		PreviewMessageID: preview, PreviewEphemeral: ephemeral, CommandEphemeral: ephemeralCommand(m),
		Lang: lang, Taken: d.taken, Album: d.album, Note: d.note, UserID: m.From.ID,
	}
	if d.clip {
		run.ClipFileID, run.ClipBytes, run.ClipSeconds = d.source.fileID, d.source.size, d.clipSeconds
	}
	if err := f.cfg.Store.AddChatRun(ctx, run); err != nil {
		f.removePreview(ctx, run)
		f.cancel(ctx, d.id)
		return f.fail(ctx, m, lang, err)
	}
	return nil
}

// claim marks a command's key as being worked. The job exists only once
// its files are downloaded and kept, so until then a second copy of the
// command (Image pressed twice on the question of a DM, a replayed update)
// would download and keep them all again for a draft the key then refuses.
// ok is false while another works the key.
func (f *Flow) claim(key string) (release func(), ok bool) {
	if _, busy := f.drafting.LoadOrStore(key, struct{}{}); busy {
		return nil, false
	}
	return func() { f.drafting.Delete(key) }, true
}

// fail tells the chat a command could not be worked. The error goes on to
// the log.
func (f *Flow) fail(ctx context.Context, m *tg.Message, lang string, err error) error {
	if rerr := f.reply(ctx, m, errorText(lang, err)); rerr != nil {
		f.log.Warn("failure not told", "chat", m.Chat.ID, "error", rerr)
	}
	return err
}

// draft collects the photos, keeps them, prices the run and makes the job,
// on the person's default model where it takes the run, else on framy's
// pick among the models their keys run (onKey). A refusal is what to answer
// with instead, when the run cannot start: no key of theirs runs it. A zero
// id with no refusal is a job the same command made already.
func (f *Flow) draft(ctx context.Context, m *tg.Message, src found, prompt, key, dir string) (draft, refusal, error) {
	lang := f.langOf(ctx, m)
	user := m.From.ID
	if r, err := f.keyless(ctx, user, lang); r.text != "" || err != nil {
		return draft{}, r, err
	}
	d := draft{offer: catalog.Offer{Kind: catalog.Image}}
	photos := src.photos
	if src.group != "" {
		photos, d.note = f.album(ctx, m.Chat.ID, src.group, photos)
	}
	if len(photos) > maxPhotos {
		d.album = len(photos)
		photos = photos[:maxPhotos]
		d.note = noteCut
	}
	inputs, sizes, paths, err := f.keep(ctx, user, dir, photos)
	if err != nil {
		return d, refusal{}, err
	}
	d.paths, d.taken, d.images = paths, len(inputs), sizes
	if d.quote, err = f.quote(ctx, user, lang); err != nil {
		return d, refusal{}, err
	}
	if r, err := f.onKey(ctx, user, lang, prompt, &d); r.text != "" || err != nil {
		return draft{}, r, err
	}
	if err := f.queueDraft(ctx, newJob(m, key, prompt, inputs, &d), &d); err != nil || d.id == 0 {
		return draft{}, refusal{}, err
	}
	return d, refusal{}, nil
}

// draftMotion keeps the photo, if there is one, and makes the job of a
// video from the prompt with the photo as its start frame, on a model a key
// of the person's runs (onKey). A video takes one start frame, so of more
// photos the first goes.
func (f *Flow) draftMotion(ctx context.Context, m *tg.Message, src found, prompt, key, dir string) (draft, refusal, error) {
	lang := f.langOf(ctx, m)
	user := m.From.ID
	if r, err := f.keyless(ctx, user, lang); r.text != "" || err != nil {
		return draft{}, r, err
	}
	photos := src.photos
	if len(photos) > maxStartFrames {
		photos = photos[:maxStartFrames]
	}
	inputs, sizes, paths, err := f.keep(ctx, user, dir, photos)
	if err != nil {
		return draft{}, refusal{}, err
	}
	d := draft{offer: catalog.Offer{Kind: catalog.Video}, paths: paths, taken: len(inputs), images: sizes}
	if d.quote, err = f.quote(ctx, user, lang); err != nil {
		return draft{}, refusal{}, err
	}
	if r, err := f.onKey(ctx, user, lang, prompt, &d); r.text != "" || err != nil {
		return draft{}, r, err
	}
	if err := f.queueDraft(ctx, newJob(m, key, prompt, inputs, &d), &d); err != nil || d.id == 0 {
		return draft{}, refusal{}, err
	}
	return d, refusal{}, nil
}

// maxStartFrames is how many photos a video from a prompt takes: one, its
// start frame.
const maxStartFrames = 1

// keyRefusal is the answer to a run no key of the person's runs: framy
// pays for no run, so they connect one, here OpenRouter's, whose one key
// runs most models.
func keyRefusal(lang, provider string) refusal {
	return refusal{text: t(lang, "run.key_first"), connect: cmp.Or(provider, catalog.OpenRouter)}
}

// keyless refuses a run before its files are read when the person has no
// key that runs anything: framy pays for no run.
func (f *Flow) keyless(ctx context.Context, user int64, lang string) (refusal, error) {
	have, err := f.keyProviders(ctx, user)
	if err != nil {
		return refusal{}, err
	}
	if len(have) == 0 {
		return keyRefusal(lang, ""), nil
	}
	return refusal{}, nil
}

// onKey puts the draft on the person's default model of its kind where a
// key of theirs runs it (ownModel), else on framy's pick among the models
// their keys run (keyEntry). With neither, the refusal says to connect a
// key.
func (f *Flow) onKey(ctx context.Context, user int64, lang, prompt string, d *draft) (refusal, error) {
	if e, ok := f.ownModel(ctx, user, lang, prompt, *d); ok {
		d.onOwn(e)
		return refusal{}, nil
	}
	e, ok, err := f.keyEntry(ctx, user, lang, prompt, *d)
	if err != nil {
		return refusal{}, err
	}
	if !ok {
		return keyRefusal(lang, ""), nil
	}
	d.onOwn(e)
	return refusal{}, nil
}

// priceRequest is what a run is priced by. Its first pictures are frames,
// as many as frame_images names, and the rest references, as the adapter
// sends them; video is the clip it edits.
func priceRequest(prompt string, settings map[string]any, images []price.Image, video *price.Video) price.Request {
	req := price.Request{Settings: settings, Prompt: prompt, Video: video}
	frames := frameCount(settings)
	for _, im := range images {
		if req.Frames < frames {
			req.Frames++
			continue
		}
		req.Images = append(req.Images, im)
	}
	return req
}

// requestOf prices a run by the files it takes, as kept: the pictures and
// the first clip.
func requestOf(prompt string, settings map[string]any, inputs []storage.Asset) price.Request {
	var (
		images []price.Image
		video  *price.Video
	)
	for _, a := range inputs {
		switch {
		case !strings.HasPrefix(a.ContentType, "video/"):
			images = append(images, price.Image{Width: a.Width, Height: a.Height})
		case video == nil:
			video = &price.Video{Seconds: a.Seconds, Width: a.Width, Height: a.Height, FPS: a.FPS}
		}
	}
	return priceRequest(prompt, settings, images, video)
}

// frameCount is how many frame types the frame_images setting names, as
// the job has it or as it comes back from JSON.
func frameCount(settings map[string]any) int {
	switch list := settings["frame_images"].(type) {
	case []string:
		return len(list)
	case []any:
		return len(list)
	}
	return 0
}

// newJob is the draft job of a command, as d has it.
func newJob(m *tg.Message, key, prompt string, inputs []int64, d *draft) jobs.New {
	surface := jobs.Group
	switch {
	case m.GuestQueryID != "":
		surface = jobs.Guest
	case m.Chat.Type == "private":
		surface = jobs.DM
	}
	n := jobs.New{
		UserID: m.From.ID, Surface: surface, ChatID: m.Chat.ID, MessageID: m.MessageID, DedupeKey: key,
		Offer: d.offer, Prompt: prompt, Settings: d.settings, Estimate: &d.estimate, Inputs: inputs,
	}
	if d.quote.Code != fx.USD {
		n.FX = &d.quote
	}
	return n
}

// queueDraft makes the job and puts its id in d. A zero id with no error
// is a job the same command made already.
func (f *Flow) queueDraft(ctx context.Context, n jobs.New, d *draft) error {
	id, created, err := f.cfg.Queue.Draft(ctx, n)
	if err != nil {
		return err
	}
	if created {
		d.id = id
	}
	return nil
}

// keyEntry is the model a run goes on when the person's default model does
// not take it. It is framy's own pick, as the site's composer opens on one
// (autoModel in state.js), among the models their keys run: the first the
// picker suggests for the run, else the first the Model list shows, on the
// offer, the settings and the price the list would give it. ok is false
// when no key of theirs runs a model that takes the run, and for an edit of
// a clip, which keeps its model.
func (f *Flow) keyEntry(ctx context.Context, user int64, lang, prompt string, d draft) (e entry, ok bool, err error) {
	l, err := f.listing(ctx, user, lang, prompt, d)
	if err != nil {
		return entry{}, false, err
	}
	sit := situation(d.taken)
	if d.video() {
		sit = catalog.ForVideo
	}
	place := func(p entry) int {
		if at := p.model.Traits.Recommend[sit]; at > 0 {
			return at
		}
		return math.MaxInt
	}
	for _, g := range l.groups {
		for _, p := range g.picks {
			if !p.key || p.why != "" {
				continue
			}
			if !ok || place(p) < place(e) {
				e, ok = p, true
			}
		}
	}
	return e, ok, nil
}

// clipSlack is how much longer than a run takes a clip may be and still go
// whole: a frame or so.
const clipSlack = 0.05

// draftVideo keeps the clip a command answered and makes the job that edits
// it, on the edit model a key of the person's runs (editOffer). A clip
// longer than the model takes is cut to its first seconds. A refusal is the
// text to answer with instead.
func (f *Flow) draftVideo(ctx context.Context, m *tg.Message, c clip, prompt, key, dir string) (draft, refusal, error) {
	lang := f.langOf(ctx, m)
	user := m.From.ID
	model, offer, r, err := f.editOffer(ctx, user, lang)
	if r.text != "" || err != nil {
		return draft{}, r, err
	}
	d := draft{clip: true, source: c, model: model, offer: offer, pay: payKey, settings: keySettings(model, offer, nil, 1, nil), taken: 1}
	src := filepath.Join(dir, media.In)
	if err := f.download(ctx, c.fileID, c.size, f.cfg.MaxVideo, src); err != nil {
		return draft{}, refusal{}, err
	}
	v, err := f.cfg.Clips.ProbeVideo(ctx, src)
	if err != nil {
		return draft{}, refusal{}, err
	}
	var limits catalog.SourceVideo
	if s := model.Traits.SourceVideo; s != nil {
		limits = *s
	}
	if v.Seconds < limits.MinSeconds {
		return draft{}, refusal{text: t(lang, "edit.too_short", "min", strconv.Itoa(int(math.Ceil(limits.MinSeconds))))}, nil
	}
	longest := float64(limits.MaxSeconds)
	var cut *media.Cut
	if longest > 0 && v.Seconds > longest+clipSlack {
		cut = &media.Cut{Seconds: longest}
		d.note = noteClipCut
	}
	d.clipSeconds = v.Seconds
	a, err := f.cfg.Files.KeepVideo(ctx, user, src, cut)
	if err != nil {
		return draft{}, refusal{}, err
	}
	if limits.MaxMiB > 0 && a.Bytes > int64(limits.MaxMiB)<<20 {
		return draft{}, refusal{}, &tooBigError{int64(limits.MaxMiB) << 20}
	}
	d.keptSeconds = a.Seconds
	poster, err := f.cfg.Clips.Poster(ctx, dir)
	if err != nil {
		return draft{}, refusal{}, err
	}
	d.paths = []string{poster}
	d.estimate = price.Of(model, offer, priceRequest(prompt, d.settings, nil, &price.Video{Seconds: a.Seconds, Width: a.Width, Height: a.Height, FPS: a.FPS}))
	if d.quote, err = f.quote(ctx, user, lang); err != nil {
		return draft{}, refusal{}, err
	}
	if err := f.queueDraft(ctx, newJob(m, key, prompt, []int64{a.ID}, &d), &d); err != nil || d.id == 0 {
		return draft{}, refusal{}, err
	}
	return d, refusal{}, nil
}

// editOffer is the model an edit of a clip goes on, and its offer on a key
// of the person's: the first edit model the picker suggests (the catalog's
// video_edit) that one of their keys runs, at the first provider of
// providerOrder they have a key for. With none, the refusal says to connect
// the key of the first suggestion's provider.
func (f *Flow) editOffer(ctx context.Context, user int64, lang string) (catalog.Model, catalog.Offer, refusal, error) {
	models, err := f.cfg.Store.Catalog(ctx)
	if err != nil {
		return catalog.Model{}, catalog.Offer{}, refusal{}, err
	}
	have, err := f.keyProviders(ctx, user)
	if err != nil {
		return catalog.Model{}, catalog.Offer{}, refusal{}, err
	}
	var editors []catalog.Model
	for _, m := range models {
		if m.Kind == catalog.Video && m.Traits.SourceVideo != nil && m.Traits.SourceVideo.Required && m.Traits.Recommend[catalog.ForVideoEdit] > 0 {
			editors = append(editors, m)
		}
	}
	slices.SortStableFunc(editors, func(a, b catalog.Model) int {
		return cmp.Compare(a.Traits.Recommend[catalog.ForVideoEdit], b.Traits.Recommend[catalog.ForVideoEdit])
	})
	if len(editors) == 0 {
		return catalog.Model{}, catalog.Offer{}, refusal{}, errNoEditModel
	}
	connect := ""
	for _, m := range editors {
		offers := slices.Clone(m.Offers)
		slices.SortStableFunc(offers, func(a, b catalog.Offer) int {
			return cmp.Compare(providerRank(providerOrder, a.Provider), providerRank(providerOrder, b.Provider))
		})
		for _, o := range offers {
			if have[o.Provider] {
				return m, o, refusal{}, nil
			}
		}
		if connect == "" && len(offers) > 0 {
			connect = offers[0].Provider
		}
	}
	return catalog.Model{}, catalog.Offer{}, keyRefusal(lang, connect), nil
}

// errNoEditModel: the catalog suggests no model that edits a clip.
var errNoEditModel = errors.New("no model that edits a clip is offered")

// chatAction is what the chat sees framy doing while a run of the kind is
// made.
func chatAction(video bool) string {
	if video {
		return "upload_video"
	}
	return "upload_photo"
}

// album is the photos of the album a command answered, and the note about
// what was taken: the one photo when the album cannot be read.
func (f *Flow) album(ctx context.Context, chatID int64, group string, one []photo) ([]photo, string) {
	if f.albums == nil {
		return one, noteAlbumOne
	}
	items, err := f.albums.Album(ctx, chatID, group, albumQuiet, albumMax)
	if err != nil {
		f.log.Warn("album unread; taking the one photo", "chat", chatID, "error", err)
		return one, noteAlbumOne
	}
	var photos []photo
	for _, it := range items {
		// A video in the album is not a photo to edit; a picture sent as a
		// file is one (db.AlbumPhoto).
		if it.Kind == db.AlbumPhoto {
			photos = append(photos, photo{fileID: it.FileID, size: it.FileSize, w: it.Width, h: it.Height})
		}
	}
	if len(photos) == 0 {
		photos = one
	}
	whole, err := f.albums.SeesEveryMessage(ctx, chatID)
	if err != nil {
		f.log.Warn("admin rights unread", "chat", chatID, "error", err)
	}
	switch {
	case whole:
		return photos, ""
	case len(photos) == 1:
		return photos, noteAlbumOne
	}
	return photos, noteAlbumPart
}

// keep downloads the photos from Telegram and keeps them as the person's
// files, the run's inputs in order. paths are the normalized pictures in dir,
// which the preview is drawn from.
func (f *Flow) keep(ctx context.Context, user int64, dir string, photos []photo) (ids []int64, sizes []price.Image, paths []string, err error) {
	for i, p := range photos {
		raw := filepath.Join(dir, fmt.Sprintf("raw-%d", i))
		if err := f.download(ctx, p.fileID, p.size, f.cfg.MaxDownload, raw); err != nil {
			return nil, nil, nil, fmt.Errorf("file %d: %w", i, err)
		}
		in, err := os.Open(raw)
		if err != nil {
			return nil, nil, nil, err
		}
		path := filepath.Join(dir, fmt.Sprintf("in-%d", i))
		a, err := f.cfg.Files.UploadCopy(ctx, user, in, path)
		in.Close()
		os.Remove(raw)
		if err != nil {
			return nil, nil, nil, err
		}
		ids = append(ids, a.ID)
		sizes = append(sizes, price.Image{Width: a.Width, Height: a.Height})
		paths = append(paths, path)
	}
	return ids, sizes, paths, nil
}

// download reads a file from Telegram into dst. One over limit, by what the
// message says or by what getFile says, is a tooBigError; one over
// Telegram's own cap is errTooBig.
func (f *Flow) download(ctx context.Context, fileID string, size, limit int64, dst string) error {
	if size > limit {
		return &tooBigError{limit}
	}
	file, err := f.cfg.Telegram.GetFile(ctx, fileID)
	if err != nil {
		var apiErr *tg.APIError
		if errors.As(err, &apiErr) && strings.Contains(strings.ToLower(apiErr.Description), "file is too big") {
			return errTooBig
		}
		return fmt.Errorf("get file: %w", err)
	}
	if file.FileSize > limit {
		return &tooBigError{limit}
	}
	if err := f.cfg.Telegram.DownloadToFile(ctx, file.FilePath, dst, limit); err != nil {
		return fmt.Errorf("download file: %w", err)
	}
	return nil
}

// hasKey tells whether the person has a key for provider that the provider
// has not refused.
func (f *Flow) hasKey(ctx context.Context, user int64, provider string) (bool, error) {
	if f.cfg.Keys == nil {
		return false, nil
	}
	conns, err := f.cfg.Keys.List(ctx, user)
	if errors.Is(err, keys.ErrDisabled) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, c := range conns {
		if c.Provider == provider && c.Status != keys.Invalid && c.Allows(catalog.Image) {
			return true, nil
		}
	}
	return false, nil
}

// quote is the currency the price is shown in, and its rate: the person's
// choice, else the one of their language, else USD. A currency with no rate
// yet is shown in USD.
func (f *Flow) quote(ctx context.Context, user int64, lang string) (fx.Quote, error) {
	chosen, err := f.cfg.Store.Currency(ctx, user)
	if err != nil {
		return fx.Quote{}, err
	}
	q, err := f.cfg.Store.Quote(ctx, fx.Default(chosen, "", lang), fx.Day(f.now()))
	if errors.Is(err, fx.ErrNoRate) {
		return fx.Dollar, nil
	}
	return q, err
}

// cancel ends a draft whose preview could not be shown.
func (f *Flow) cancel(ctx context.Context, jobID int64) {
	ctx, done := detach(ctx)
	defer done()
	if err := f.cfg.Queue.Cancel(ctx, jobID); err != nil {
		f.log.Warn("draft not cancelled", "job", jobID, "error", err)
	}
}

// removePreview deletes the message that shows a run before Generate, in
// the chat or the requester's own, and the run's panel.
func (f *Flow) removePreview(ctx context.Context, run db.ChatRun) {
	if guest(run) {
		f.guestEnd(ctx, run)
		return
	}
	f.dropPanel(ctx, run)
	if run.PreviewEphemeral {
		f.deleteEphemeral(ctx, run.ChatID, run.UserID, run.PreviewMessageID)
		return
	}
	f.deleteMessage(ctx, run.ChatID, run.PreviewMessageID)
}

// dropPanel deletes the run's Model and Settings panel, if it has one.
func (f *Flow) dropPanel(ctx context.Context, run db.ChatRun) {
	if run.PanelMessageID == 0 {
		return
	}
	f.deleteEphemeral(ctx, run.ChatID, run.UserID, run.PanelMessageID)
	if err := f.cfg.Store.SetChatRunPanel(ctx, run.JobID, 0); err != nil {
		f.log.Warn("panel not cleared", "job", run.JobID, "error", err)
	}
}

func (f *Flow) deleteEphemeral(ctx context.Context, chatID, userID, ephemeralID int64) {
	if ephemeralID == 0 {
		return
	}
	// An ephemeral message may be gone already: Telegram lets them expire.
	if err := f.cfg.Telegram.DeleteEphemeralMessage(ctx, chatID, userID, ephemeralID); err != nil {
		f.log.Debug("ephemeral message not deleted", "chat", chatID, "message", ephemeralID, "error", err)
	}
}

// cleanupTries is how many holds of a chat a delete waits out before it
// gives up.
const cleanupTries = 3

// deleteMessage deletes a message of framy's that is done with: the loop
// under a result, a preview that expired, a question that was answered.
// Left out, it would sit in the chat for good; waited for in the call, a
// chat Telegram asked to wait for would hold up the round, and with it every
// other chat, or be refused past maxHold. So a delete to a held chat, or one
// that Telegram answers with a 429, goes in the background once the wait is
// over.
func (f *Flow) deleteMessage(ctx context.Context, chatID, messageID int64) {
	if messageID == 0 || f.tryDelete(ctx, chatID, messageID) {
		return
	}
	f.wg.Go(func() {
		for range cleanupTries {
			if f.pace.sleep(ctx, f.pace.left(chatID)) != nil || f.tryDelete(ctx, chatID, messageID) {
				return
			}
		}
		f.log.Warn("message not deleted: Telegram kept asking to wait", "chat", chatID, "message", messageID)
	})
}

// tryDelete deletes a message unless Telegram asks to wait first. It
// reports false when the delete is still to be done.
func (f *Flow) tryDelete(ctx context.Context, chatID, messageID int64) bool {
	err := f.cfg.Telegram.DeleteMessage(noWait(ctx), chatID, messageID)
	if errors.Is(err, errHeld) || tg.IsTooManyRequests(err) {
		return false
	}
	if err != nil {
		f.log.Warn("message not deleted", "chat", chatID, "message", messageID, "error", err)
	}
	return true
}

// detach lets the cleanup after a failure finish when the failure was the
// end of ctx.
func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
}
