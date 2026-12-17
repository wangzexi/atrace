package api

// visitorView is what a visitor sees of an entry. It is built field by field from an allow-list, so a field
// added to webEntry later is private until it is listed here: the words and pictures of what the owner
// published, the owner's replies that were published one by one, a quoted post only when it is public itself.
// Never other people's replies, internal ids, or the machine a conversation ran on (its device, working
// directory and environment are in its meta, and its native id is the session id).
func visitorView(x webEntry) webEntry {
	conversation := x.conversation
	v := webEntry{conversation: conversation, Day: x.Day, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, ChatSelf: x.ChatSelf, MessageCount: x.MessageCount,
		Gone: x.Gone, Dropped: x.Dropped, Public: x.Public, Alias: x.Alias, PublicRef: x.PublicRef, ID: x.ID, Type: x.Type, Source: x.Source, Actor: x.Actor, ActorID: x.ActorID,
		URL: x.URL, Observed: x.Observed, Quote: visitorPost(x.Quote, conversation), ReplyTo: visitorPost(x.ReplyTo, conversation)}
	v.Published = x.Published
	v.Post = visitorPost(x.Post, conversation)
	if v.Post != nil && v.ReplyTo == nil {
		v.Post.InReplyTo = ""
	}
	// A visitor is given the address of what is public, not its number in the archive: the numbers can be counted,
	// and they change when the archive is read in again.
	if x.PublicRef != "" {
		v.Ref = x.PublicRef
		if conversation {
			v.URL = "/" + x.PublicRef
			if v.Post != nil {
				v.Post.URL = v.URL
			}
		}
		// the card of one day of a conversation has no address of its own: it is a key for the list
		if x.Day != "" {
			v.Ref = x.PublicRef + "-" + x.Day
		}
	}
	if conversation {
		v.ID, v.ActorID = v.Ref, ""
		if v.Post != nil {
			v.Post.ID = v.Ref
		}
	}
	v.Replies = []webReply{}
	for _, r := range x.Replies {
		// a conversation is public as a whole; for a post only the replies that are public themselves
		if !conversation && !r.Public {
			continue
		}
		reply := webReply{Ref: r.PublicRef, PublicRef: r.PublicRef, Gone: r.Gone, Public: r.Public, Kind: r.Kind, IsSelf: r.IsSelf, Tools: r.Tools, Author: r.Author, AuthorID: r.AuthorID, Published: r.Published, Content: r.Content}
		if conversation {
			reply.AuthorID = ""
		}
		v.Replies = append(v.Replies, reply)
	}
	return v
}

func visitorPost(p *webPost, conversation bool) *webPost {
	if p == nil {
		return nil
	}
	v := &webPost{InReplyTo: p.InReplyTo, ID: p.ID, Author: p.Author, AuthorID: p.AuthorID, Title: p.Title, Content: p.Content, Published: p.Published, URL: p.URL, Images: p.Images, Videos: p.Videos, LivePhotos: p.LivePhotos, Attachments: p.Attachments}
	if conversation {
		v.AuthorID = ""
	}
	return v
}
