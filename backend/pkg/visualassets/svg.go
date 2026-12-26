package visualassets

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"

	maxSVGElements = 4096
	maxSVGDepth    = 32
	// A <use> may reference a group of further uses; with at most 8 the expansion product stays small.
	maxSVGUses = 8
	// The rasterizer copies every stop of a gradient for each shape that it fills, and reads the rules of a class again for each element that has it.
	maxSVGStops  = 256
	maxSVGStyles = 16 << 10

	// The root element, the style element and attribute, and the reference attribute.
	svgName   = "svg"
	styleName = "style"
	hrefName  = "href"
)

// svgDoctype is the declaration of an SVG document of the W3C, with no subset of its own.
var svgDoctype = regexp.MustCompile(`^DOCTYPE\s+svg(\s+PUBLIC\s+"-//W3C//DTD SVG [A-Za-z0-9. ]+//EN"\s+"https?://www\.w3\.org/[A-Za-z0-9./-]+")?\s*$`)

// Elements the rasterizer draws. Everything else in the SVG namespace that is
// not refused below is dropped together with its subtree.
//
//nolint:gochecknoglobals // A constant table.
var svgDrawn = map[string]bool{
	svgName: true, "g": true, "defs": true, "title": true, "desc": true, styleName: true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true, "polyline": true, "polygon": true,
	"linearGradient": true, "radialGradient": true, "stop": true, "use": true,
}

// Elements that can run code, load another document or resource, or change
// the drawing over time. A document containing one is refused, not repaired.
//
//nolint:gochecknoglobals // A constant table.
var svgRefused = map[string]bool{
	"script": true, "foreignObject": true, "image": true, "feImage": true, "iframe": true, "embed": true,
	"object": true, "a": true, "animate": true, "animateMotion": true, "animateTransform": true, "set": true,
	"discard": true, "handler": true, "listener": true, "audio": true, "video": true, "canvas": true,
	"font-face-uri": true, "cursor": true,
}

// Presentation and geometry attributes the rasterizer reads. Others are dropped.
//
//nolint:gochecknoglobals // A constant table.
var svgAttributes = map[string]bool{
	"id": true, "class": true, styleName: true, "viewBox": true, "width": true, "height": true,
	"x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"fx": true, "fy": true, "d": true, "points": true, "transform": true, "offset": true, hrefName: true,
	"fill": true, "fill-opacity": true, "fill-rule": true, "clip-rule": true, "opacity": true, "color": true,
	"stroke": true, "stroke-width": true, "stroke-opacity": true, "stroke-linecap": true, "stroke-linejoin": true, "stroke-miterlimit": true,
	"stop-color": true, "stop-opacity": true, "gradientUnits": true, "gradientTransform": true, "spreadMethod": true,
	"display": true, "visibility": true,
}

// sanitizeSVG refuses scripts, event handlers, external references and
// foreign content, and returns a re-serialized document containing only the
// elements and attributes the rasterizer draws. Dashes are never kept: a tiny
// dash array over a long path is unbounded rasterizer work.
//
//nolint:gocognit,gocyclo,cyclop,funlen // One token pass keeps every refusal next to the token it inspects.
func sanitizeSVG(data []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	decoder.CharsetReader = func(label string, _ io.Reader) (io.Reader, error) {
		return nil, fmt.Errorf("%w: charset %q", ErrUnsafe, label)
	}
	// The rasterizer knows a gradient only once it has read it, and many programs write them last: they are written first.
	var root, body, gradients bytes.Buffer
	out := &root
	gradient := 0      // the depth of the outermost gradient that is open
	var stack []string // element names, "" when dropped
	dropped := 0       // depth inside a dropped subtree
	elements, uses, stops, styles := 0, 0, 0, 0
	sawRoot := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
		}
		switch t := token.(type) {
		case xml.Directive:
			// Entity expansion and external DTDs. The plain declaration that drawing programs write says nothing, and
			// nothing is fetched for it: it is dropped.
			if !sawRoot && svgDoctype.Match(t) {
				continue
			}
			return nil, fmt.Errorf("%w: document type declaration", ErrUnsafe)
		case xml.ProcInst:
			if t.Target != "xml" {
				return nil, fmt.Errorf("%w: processing instruction %q", ErrUnsafe, t.Target)
			}
		case xml.Comment:
		case xml.StartElement:
			elements++
			if elements > maxSVGElements || len(stack) >= maxSVGDepth {
				return nil, fmt.Errorf("%w: SVG is too complex", ErrTooLarge)
			}
			name := t.Name.Local
			if svgRefused[name] || strings.EqualFold(t.Name.Space, "http://www.w3.org/1999/xhtml") {
				return nil, fmt.Errorf("%w: <%s>", ErrUnsafe, name)
			}
			for _, attr := range t.Attr {
				if err = refusedAttribute(attr); err != nil {
					return nil, err
				}
			}
			if !sawRoot {
				if name != svgName || (t.Name.Space != "" && t.Name.Space != svgNamespace) {
					return nil, fmt.Errorf("%w: root element is not <svg>", ErrInvalidImage)
				}
				sawRoot = true
			} else if len(stack) == 0 {
				return nil, fmt.Errorf("%w: content after the root element", ErrInvalidImage)
			}
			if dropped > 0 || (t.Name.Space != "" && t.Name.Space != svgNamespace) || !svgDrawn[name] {
				dropped++
				stack = append(stack, "")
				continue
			}
			if name == "use" {
				uses++
				if uses > maxSVGUses {
					return nil, fmt.Errorf("%w: too many <use> elements", ErrTooLarge)
				}
			}
			if name == "stop" {
				stops++
				if stops > maxSVGStops {
					return nil, fmt.Errorf("%w: too many gradient stops", ErrTooLarge)
				}
			}
			stack = append(stack, name)
			if gradient == 0 && strings.HasSuffix(name, "Gradient") {
				gradient = len(stack)
				out = &gradients
			}
			out.WriteByte('<')
			out.WriteString(name)
			if name == svgName && len(stack) == 1 {
				out.WriteString(` xmlns="` + svgNamespace + `"`)
			}
			for _, attr := range t.Attr {
				value, keep := keptAttribute(attr)
				if !keep {
					continue
				}
				out.WriteByte(' ')
				out.WriteString(attr.Name.Local)
				out.WriteString(`="`)
				if err = xml.EscapeText(out, []byte(value)); err != nil {
					return nil, err
				}
				out.WriteByte('"')
			}
			out.WriteByte('>')
			if len(stack) == 1 {
				out = &body
			}
		case xml.EndElement:
			name := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if name == "" {
				dropped--
				continue
			}
			out.WriteString("</" + name + ">")
			if gradient > len(stack) {
				gradient = 0
				out = &body
			}
		case xml.CharData:
			if dropped > 0 || len(stack) == 0 {
				continue
			}
			if stack[len(stack)-1] == styleName {
				if styles += len(t); styles > maxSVGStyles {
					return nil, fmt.Errorf("%w: style sheet is too long", ErrTooLarge)
				}
				if err = refusedStyleSheet(string(t)); err != nil {
					return nil, err
				}
			}
			if err = xml.EscapeText(out, t); err != nil {
				return nil, err
			}
		}
	}
	if !sawRoot {
		return nil, fmt.Errorf("%w: not an SVG document", ErrInvalidImage)
	}
	if gradients.Len() != 0 {
		root.WriteString("<defs>")
		_, _ = gradients.WriteTo(&root)
		root.WriteString("</defs>")
	}
	_, _ = body.WriteTo(&root)
	return root.Bytes(), nil
}

func refusedAttribute(attr xml.Attr) error {
	name := strings.ToLower(attr.Name.Local)
	if strings.HasPrefix(name, "on") {
		return fmt.Errorf("%w: event attribute %q", ErrUnsafe, attr.Name.Local)
	}
	if name == hrefName || name == "src" {
		if !strings.HasPrefix(strings.TrimSpace(attr.Value), "#") {
			return fmt.Errorf("%w: external reference", ErrUnsafe)
		}
	}
	return refusedValue(attr.Value)
}

// refusedValue refuses script URLs and any url() other than a same-document fragment.
func refusedValue(value string) error {
	compact := strings.ToLower(strings.Join(strings.Fields(value), ""))
	if strings.Contains(compact, "javascript:") || strings.Contains(compact, "data:") || strings.Contains(compact, "expression(") {
		return fmt.Errorf("%w: script or data URL", ErrUnsafe)
	}
	for rest := compact; ; {
		_, after, found := strings.Cut(rest, "url(")
		if !found {
			return nil
		}
		after = strings.TrimLeft(after, `'"`)
		if !strings.HasPrefix(after, "#") {
			return fmt.Errorf("%w: external url()", ErrUnsafe)
		}
		rest = after
	}
}

func refusedStyleSheet(css string) error {
	if strings.ContainsAny(css, `@\`) || strings.Contains(strings.ToLower(css), "dash") {
		return fmt.Errorf("%w: unsupported style sheet", ErrUnsafe)
	}
	return refusedValue(css)
}

// keptAttribute returns the value to write for an attribute the rasterizer reads.
// Inline style keeps only declarations of allowed properties.
func keptAttribute(attr xml.Attr) (string, bool) {
	switch attr.Name.Space {
	case "", svgNamespace, xlinkNamespace:
	default:
		return "", false
	}
	if attr.Name.Space == xlinkNamespace && attr.Name.Local != hrefName || !svgAttributes[attr.Name.Local] {
		return "", false
	}
	if attr.Name.Local != styleName {
		return attr.Value, true
	}
	var kept []string
	for declaration := range strings.SplitSeq(attr.Value, ";") {
		property, value, ok := strings.Cut(declaration, ":")
		property = strings.TrimSpace(property)
		if ok && property != styleName && property != hrefName && svgAttributes[property] {
			kept = append(kept, property+":"+strings.TrimSpace(value))
		}
	}
	return strings.Join(kept, ";"), len(kept) > 0
}
