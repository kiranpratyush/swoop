package studio

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	slash "path"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

// What is needed to read the files of others: parts in a zip, XML as a tree, and colours
// that refer to a theme.

const mostUnpacked = 400 << 20 // a file that grows beyond that is not a deck

func unpack(b []byte) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("this is not a .pptx or .potx that can be read: it may be protected, or in the old format; save it as .pptx in PowerPoint first")
	}
	out, left := map[string][]byte{}, int64(mostUnpacked)
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		c, err := io.ReadAll(io.LimitReader(r, left+1))
		r.Close()
		if err != nil {
			return nil, err
		}
		if left -= int64(len(c)); left < 0 {
			return nil, errors.New("the file is too large")
		}
		out[strings.TrimPrefix(f.Name, "/")] = c
	}
	if out["ppt/presentation.xml"] == nil {
		return nil, errors.New("this is not a presentation")
	}
	return out, nil
}

// elem is an element of XML, by its bare name. An attribute that refers to another part is
// called "r:" and its name.
type elem struct {
	name string
	attr map[string]string
	kids []*elem
	text string
}

func tree(b []byte) (*elem, error) {
	top := &elem{}
	at := []*elem{top}
	for d := xml.NewDecoder(bytes.NewReader(b)); ; {
		t, err := d.Token()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		in := at[len(at)-1]
		switch e := t.(type) {
		case xml.StartElement:
			n := &elem{name: e.Name.Local, attr: map[string]string{}}
			for _, a := range e.Attr {
				k := a.Name.Local
				if strings.HasSuffix(a.Name.Space, "/relationships") {
					k = "r:" + k
				}
				n.attr[k] = a.Value
			}
			in.kids = append(in.kids, n)
			if len(at) > 200 {
				return nil, errors.New("nested too deeply")
			}
			at = append(at, n)
		case xml.EndElement:
			at = at[:len(at)-1]
		case xml.CharData:
			in.text += string(e)
		}
	}
	if len(top.kids) == 0 {
		return nil, errors.New("empty")
	}
	return top.kids[0], nil
}

// at follows names downwards. Every method can be called on what is not there.
func (n *elem) at(names ...string) *elem {
	for _, s := range names {
		if n == nil {
			return nil
		}
		var next *elem
		for _, k := range n.kids {
			if k.name == s {
				next = k
				break
			}
		}
		n = next
	}
	return n
}

func (n *elem) get(k string) string {
	if n == nil {
		return ""
	}
	return n.attr[k]
}

func (n *elem) num(k string, or float64) float64 {
	if v, err := strconv.ParseFloat(n.get(k), 64); err == nil {
		return v
	}
	return or
}

func (n *elem) all(name string, f func(*elem)) {
	if n == nil {
		return
	}
	for _, k := range n.kids {
		if k.name == name {
			f(k)
		}
		k.all(name, f)
	}
}

// refs are the parts that a part refers to, by id.
func refs(files map[string][]byte, part string) map[string]rel {
	out := map[string]rel{}
	n, err := tree(files[relsOf(part)])
	if err != nil {
		return out
	}
	for _, k := range n.kids {
		t := k.get("Target")
		if k.get("TargetMode") != "External" {
			if strings.HasPrefix(t, "/") {
				t = t[1:]
			} else {
				t = slash.Join(slash.Dir(part), t)
			}
		} else {
			t = ""
		}
		kind := k.get("Type")
		out[k.get("Id")] = rel{k.get("Id"), kind[strings.LastIndex(kind, "/")+1:], t}
	}
	return out
}

func relsOf(part string) string {
	if part == "" { // of the whole
		return "_rels/.rels"
	}
	return slash.Join(slash.Dir(part), "_rels", slash.Base(part)+".rels")
}

func linked(files map[string][]byte, part, kind string) string {
	for _, r := range refs(files, part) {
		if r.kind == kind {
			return r.target
		}
	}
	return ""
}

// palette are the colours that names in a file stand for.
type palette map[string]Ink

// read finds the colour in an element that has one, such as a fill.
func (p palette) read(n *elem, given Ink) (Ink, bool) {
	if n == nil {
		return Ink{}, false
	}
	for _, k := range n.kids {
		c, ok := Ink{}, true
		switch k.name {
		case "srgbClr":
			c, ok = colour("#" + k.get("val"))
		case "sysClr":
			c, ok = colour("#" + k.get("lastClr"))
		case "prstClr":
			x, found := colornames.Map[strings.ToLower(k.get("val"))]
			c, ok = Ink{x.R, x.G, x.B, 1}, found
		case "schemeClr":
			if k.get("val") == "phClr" {
				c = given
			} else {
				c, ok = p[k.get("val")]
			}
		default:
			continue
		}
		if ok {
			return change(c, k.kids), true
		}
	}
	return Ink{}, false
}

// change applies what is said about a colour: lighter, weaker, seen through.
func change(c Ink, by []*elem) Ink {
	for _, m := range by {
		v := m.num("val", 100000) / 100000
		h, s, l := c.hsl()
		a := c.A
		switch m.name {
		case "alpha":
			c.A = v
			continue
		case "lumMod":
			l *= v
		case "lumOff":
			l += v
		case "satMod":
			s *= v
		case "satOff":
			s += v
		case "hueOff":
			h += v * 100000 / 60000
		case "tint":
			c = white.mix(c, v)
			c.A = a
			continue
		case "shade":
			c = Ink{0, 0, 0, 1}.mix(c, v)
			c.A = a
			continue
		default:
			continue
		}
		c = fromHSL(h, min(max(s, 0), 1), min(max(l, 0), 1))
		c.A = a
	}
	return c
}

// fill is a colour for an area: of a gradient, the middle of its colours.
func (p palette) fill(n *elem, given Ink) (Ink, bool) {
	if n.at("noFill") != nil {
		return Ink{}, true
	}
	if c, ok := p.read(n.at("solidFill"), given); ok {
		return c, true
	}
	var sum [4]float64
	of := 0.0
	n.at("gradFill", "gsLst").all("gs", func(g *elem) {
		if c, ok := p.read(g, given); ok {
			of++
			for i, v := range [4]float64{float64(c.R), float64(c.G), float64(c.B), c.A} {
				sum[i] += v
			}
		}
	})
	if of == 0 {
		return Ink{}, false
	}
	f := func(v float64) uint8 { return uint8(math.Round(v / of)) }
	return Ink{f(sum[0]), f(sum[1]), f(sum[2]), sum[3] / of}, true
}

// readDeck gives the text of any presentation as make takes it, and says how much of its
// design lies in the slides themselves, where no template can reach it.
func readDeck(b []byte) (text, about string, err error) {
	files, err := unpack(b)
	if err != nil {
		return "", "", err
	}
	pres, err := tree(files["ppt/presentation.xml"])
	if err != nil {
		return "", "", err
	}
	to := refs(files, "ppt/presentation.xml")
	var pages []string
	grounds, fixed, vacant, left := 0, 0, 0, 0
	pres.at("sldIdLst").all("sldId", func(id *elem) {
		part := to[id.get("r:id")].target
		s, err := tree(files[part])
		if err != nil {
			return
		}
		if s.at("cSld", "bg") != nil {
			grounds++
		}
		own := false
		s.all("srgbClr", func(*elem) { own = true })
		if own {
			fixed++
		}
		title, body, empty := "", "", false
		var walk func(n *elem)
		walk = func(n *elem) {
			for _, k := range n.kids {
				switch k.name {
				case "grpSp":
					walk(k)
				case "pic":
					left++
				case "graphicFrame":
					if t := k.at("graphic", "graphicData", "tbl"); t != nil {
						body += "\n" + readTable(t) + "\n"
					} else {
						left++
					}
				case "sp":
					ph := k.at("nvSpPr", "nvPr", "ph")
					lines := paragraphs(k.at("txBody"))
					t := ph.get("type")
					switch {
					case t == "sldNum" || t == "ftr" || t == "dt":
					case len(lines) == 0:
						empty = empty || ph != nil && t != "pic"
					case t == "title" || t == "ctrTitle":
						title = strings.TrimSpace(strings.Join(lines, " "))
					case len(lines) > 1 && headed(k.at("txBody")): // a card
						body += "\n- **" + strings.TrimSpace(lines[0]) + "**: " + strings.Join(strings.Fields(strings.Join(lines[1:], " ")), " ")
					case len(lines) == 1 && !strings.HasPrefix(lines[0], " "):
						body += "\n" + lines[0] + "\n"
					default:
						for _, l := range lines {
							in := len(l) - len(strings.TrimLeft(l, " "))
							body += "\n" + l[:in] + "- " + l[in:]
						}
						body += "\n"
					}
				}
			}
		}
		if t := s.at("cSld", "spTree"); t != nil {
			walk(t)
		}
		if empty {
			vacant++
		}
		mark := "## "
		if len(pages) == 0 {
			mark = "# "
		}
		page := strings.TrimSpace(mark + title + "\n" + body)
		if title == "" {
			page = strings.TrimSpace(body)
		}
		if n := linked(files, part, "notesSlide"); n != "" {
			if t, err := tree(files[n]); err == nil {
				t.all("sp", func(k *elem) {
					if l := paragraphs(k.at("txBody")); k.at("nvSpPr", "nvPr", "ph").get("type") == "body" && len(l) > 0 {
						page += "\n\nNotes: " + strings.Join(l, "\n")
					}
				})
			}
		}
		pages = append(pages, page)
	})
	about = fmt.Sprintf("%d slides. Of these, %d have a background of their own, %d have fixed colours and %d have an empty place for text: there a template does not show.", len(pages), grounds, fixed, vacant)
	if left > 0 {
		about += fmt.Sprintf(" %d pictures, charts or drawings are not in this text.", left)
	}
	return strings.Join(pages, "\n\n---\n\n"), about, nil
}

func paragraphs(body *elem) (out []string) {
	if body == nil {
		return nil
	}
	for _, p := range body.kids {
		if p.name != "p" {
			continue
		}
		s := ""
		for _, r := range p.kids {
			switch r.name {
			case "r", "fld":
				if t := r.at("t"); t != nil {
					s += t.text
				}
			case "br":
				s += " "
			}
		}
		if s = strings.Join(strings.Fields(s), " "); s != "" {
			out = append(out, strings.Repeat("  ", int(min(max(p.at("pPr").num("lvl", 0), 0), 4)))+s)
		}
	}
	return out
}

// headed reports whether a text begins with a line in bold, and only that is bold.
func headed(body *elem) bool {
	n, bold := 0, 0
	for _, p := range body.kids {
		if p.name != "p" || p.at("r") == nil {
			continue
		}
		n++
		if b := p.at("r", "rPr").get("b"); b == "1" || b == "true" {
			if bold++; n > 1 {
				return false
			}
		}
	}
	return n > 1 && bold == 1
}

func readTable(t *elem) string {
	var rows []string
	for _, r := range t.kids {
		if r.name != "tr" {
			continue
		}
		l, n := "|", 0
		for _, c := range r.kids {
			if c.name == "tc" {
				l += " " + strings.ReplaceAll(strings.TrimSpace(strings.Join(paragraphs(c.at("txBody")), " ")), "|", "/") + " |"
				n++
			}
		}
		rows = append(rows, l)
		if len(rows) == 1 {
			rows = append(rows, "|"+strings.Repeat("---|", n))
		}
	}
	return strings.Join(rows, "\n")
}
