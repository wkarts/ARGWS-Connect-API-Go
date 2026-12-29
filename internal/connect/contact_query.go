package connect

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	"go.mau.fi/whatsmeow/types"
)

// Node fetchContacts uses exact tenant-scoped remoteJid/id/pushName filters,
// optional offset (page size) and one-based page. Unpaged requests return all.
type contactQuery struct {
	remote, id, name string
	take, skip       int
}

func contactInteger(v any, fallback, bound int) (int, error) {
	if v == nil {
		return fallback, nil
	}
	var n int64
	switch x := v.(type) {
	case float64:
		if math.Trunc(x) != x || x < 0 || x > float64(bound) {
			return 0, bad("Invalid contact pagination")
		}
		n = int64(x)
	case int:
		n = int64(x)
	case int64:
		n = x
	case json.Number:
		var e error
		n, e = x.Int64()
		if e != nil {
			return 0, bad("Invalid contact pagination")
		}
	case string:
		// URL query parameters are strings.
		var e error
		n, e = strconv.ParseInt(x, 10, 64)
		if e != nil {
			return 0, bad("Invalid contact pagination")
		}
	default:
		return 0, bad("Invalid contact pagination")
	}
	if n < 0 || n > int64(bound) {
		return 0, bad("Invalid contact pagination")
	}
	if n == 0 {
		return fallback, nil
	}
	return int(n), nil
}

func parseContactQuery(b Object) (contactQuery, error) {
	var q contactQuery
	w, e := queryObject(b["where"])
	if e != nil {
		return q, e
	}
	for k, v := range w {
		var dst *string
		switch k {
		case "remoteJid":
			dst = &q.remote
		case "id":
			dst = &q.id
		case "pushName":
			dst = &q.name
		default:
			if v != nil {
				return q, ErrUnsupported
			}
			continue
		}
		*dst, e = queryText(v)
		if e != nil {
			return q, e
		}
	}
	if q.remote != "" && !strings.Contains(q.remote, "@") {
		j, er := jid(q.remote)
		if er != nil {
			return q, er
		}
		q.remote = j.String()
	}
	q.take, e = contactInteger(b["offset"], 0, 1000000)
	if e != nil {
		return q, e
	}
	page, e := contactInteger(b["page"], 1, 1000000)
	if e != nil {
		return q, e
	}
	if page > 1 && q.take == 0 {
		return q, bad("Contact page requires offset")
	}
	if int64(page-1)*int64(q.take) > 1000000000 {
		return q, bad("Invalid contact pagination")
	}
	q.skip = (page - 1) * q.take
	return q, nil
}

func contactClassification(row Object) Object {
	isGroup := strings.HasSuffix(str(row, "remoteJid"), "@g.us")
	isSaved := str(row, "pushName") != "" || str(row, "profilePicUrl") != ""
	kind := "group_member"
	if isGroup {
		kind = "group"
	} else if isSaved {
		kind = "contact"
	}
	row["isGroup"], row["isSaved"], row["type"] = isGroup, isSaved, kind
	return row
}

// Native identity is the persisted WhatsMeow JID. Do not manufacture a Prisma
// id, profile image or created/updated timestamp when the provider lacks it.
func nativeContactRows(instance string, all map[types.JID]types.ContactInfo, q contactQuery) []Object {
	out := []Object{}
	for j, v := range all {
		remote := j.String()
		if (q.remote != "" && q.remote != remote) || (q.id != "" && q.id != remote) {
			continue
		}
		name := v.PushName
		if name == "" {
			name = v.FullName
		}
		if name == "" {
			name = v.BusinessName
		}
		if q.name != "" && q.name != name {
			continue
		}
		var pushName any
		if name != "" {
			pushName = name
		}
		out = append(out, contactClassification(Object{
			"id": remote, "instanceId": instance, "remoteJid": remote,
			"pushName": pushName, "profilePicUrl": nil, "createdAt": nil, "updatedAt": nil,
		}))
	}
	sort.Slice(out, func(i, j int) bool { return str(out[i], "remoteJid") < str(out[j], "remoteJid") })
	if q.take > 0 {
		if q.skip >= len(out) {
			return []Object{}
		}
		return out[q.skip:min(len(out), q.skip+q.take)]
	}
	return out
}
