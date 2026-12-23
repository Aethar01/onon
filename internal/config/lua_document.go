package config

import (
	"cmp"
	"context"

	lua "github.com/yuin/gopher-lua"
)

func newLuaDocumentTable(L *lua.LState, rt *Runtime) *lua.LTable {
	document := L.NewTable()
	L.SetField(document, "path", lua.LString(rt.docPath))
	L.SetField(document, "name", lua.LString(rt.docName))
	L.SetField(document, "extension", lua.LString(rt.docMeta.ext))
	L.SetField(document, "exists", lua.LBool(rt.docMeta.exists))
	if rt.docMeta.exists {
		L.SetField(document, "size_bytes", lua.LNumber(rt.docMeta.sizeBytes))
	}
	if rt.docMeta.hasPages {
		L.SetField(document, "page_count", lua.LNumber(rt.docMeta.pageCount))
	}
	L.SetField(document, "metadata", L.NewFunction(func(L *lua.LState) int {
		host, ok := rt.host.(DocumentMetadataHost)
		if !ok {
			L.RaiseError("document.metadata: viewer host unavailable")
		}
		value, err := host.Metadata()
		if err != nil {
			L.RaiseError("document.metadata: %v", err)
		}
		L.Push(luaDocumentMetadata(L, value))
		return 1
	}))
	L.SetField(document, "outline", L.NewFunction(func(L *lua.LState) int {
		host, ok := rt.host.(DocumentOutlineHost)
		if !ok {
			L.RaiseError("document.outline: viewer host unavailable")
		}
		value, err := host.Outline()
		if err != nil {
			L.RaiseError("document.outline: %v", err)
		}
		L.Push(luaOutlineItems(L, value))
		return 1
	}))
	L.SetField(document, "selection", L.NewFunction(func(L *lua.LState) int {
		host, ok := rt.host.(DocumentSelectionHost)
		if !ok {
			L.RaiseError("document.selection: viewer host unavailable")
		}
		value, err := host.Selection()
		if err != nil {
			L.RaiseError("document.selection: %v", err)
		}
		L.Push(luaDocumentSelection(L, value))
		return 1
	}))
	L.SetField(document, "page_info", L.NewFunction(func(L *lua.LState) int {
		host, ok := rt.host.(DocumentPageInfoHost)
		if !ok {
			L.RaiseError("document.page_info: viewer host unavailable")
		}
		value, err := host.PageInfo(L.CheckInt(1))
		if err != nil {
			L.RaiseError("document.page_info: %v", err)
		}
		L.Push(luaPageInfo(L, value))
		return 1
	}))
	L.SetField(document, "annotations", L.NewFunction(luaAnnotationsQuery("document.annotations", 1, func(*lua.LState) any { return rt.host })))
	editor := func(L *lua.LState, name string) DocumentAnnotationEditor {
		host, ok := rt.host.(DocumentAnnotationEditor)
		if !ok {
			L.RaiseError("document.%s: viewer host unavailable", name)
		}
		return host
	}
	L.SetField(document, "add_annotation", L.NewFunction(func(L *lua.LState) int {
		spec := L.CheckTable(1)
		page, ok := spec.RawGetString("page").(lua.LNumber)
		if !ok {
			L.ArgError(1, "expected a page")
		}
		changes := luaAnnotationChanges(L, 1)
		annotation := DocumentAnnotation{Page: int(page), Type: cmp.Or(changes.Type, "highlight"), Quads: luaRects(L, 1, spec.RawGetString("quads"))}
		if changes.Note != nil {
			annotation.Note = *changes.Note
		}
		id, err := editor(L, "add_annotation").AddAnnotation(annotation, changes.Color)
		if err != nil {
			L.RaiseError("document.add_annotation: %v", err)
		}
		L.Push(lua.LNumber(id))
		return 1
	}))
	L.SetField(document, "edit_annotation", L.NewFunction(func(L *lua.LState) int {
		page, id, changes := L.CheckInt(1), L.CheckInt(2), luaAnnotationChanges(L, 3)
		if changes == (DocumentAnnotationChanges{}) {
			L.ArgError(3, "expected a type, note or color")
		}
		if err := editor(L, "edit_annotation").EditAnnotation(page, id, changes); err != nil {
			L.RaiseError("document.edit_annotation: %v", err)
		}
		return 0
	}))
	L.SetField(document, "delete_annotation", L.NewFunction(func(L *lua.LState) int {
		if err := editor(L, "delete_annotation").DeleteAnnotation(L.CheckInt(1), L.CheckInt(2)); err != nil {
			L.RaiseError("document.delete_annotation: %v", err)
		}
		return 0
	}))
	rt.watchLua(document)
	return document
}

// luaAnnotationsQuery returns the annotations of the page at arg, or of
// every page without one, of the document host gives.
func luaAnnotationsQuery(name string, arg int, host func(*lua.LState) any) lua.LGFunction {
	return func(L *lua.LState) int {
		h, ok := host(L).(DocumentAnnotationsHost)
		if !ok {
			L.RaiseError("%s: viewer host unavailable", name)
		}
		page := 0
		if L.Get(arg) != lua.LNil {
			if page = L.CheckInt(arg); page < 1 {
				L.ArgError(arg, "expected a page from 1")
			}
		}
		annotations, err := h.Annotations(page)
		if err != nil {
			L.RaiseError("%s: %v", name, err)
		}
		table := L.NewTable()
		for _, a := range annotations {
			value := map[string]any{"id": a.ID, "page": a.Page, "type": a.Type, "text": a.Text, "note": a.Note, "author": a.Author, "bounds": rectMap(a.Bounds), "quads": rectMaps(a.Quads)}
			if a.Color != "" {
				value["color"] = a.Color
			}
			if a.Modified != 0 {
				value["modified"] = a.Modified
			}
			table.Append(luaTableFromMap(L, value))
		}
		L.Push(table)
		return 1
	}
}

// luaAnnotationChanges reads the type, note and color of the table at arg.
func luaAnnotationChanges(L *lua.LState, arg int) DocumentAnnotationChanges {
	var changes DocumentAnnotationChanges
	table := L.CheckTable(arg)
	switch kind := table.RawGetString("type").(type) {
	case *lua.LNilType:
	case lua.LString:
		changes.Type = string(kind)
	default:
		L.ArgError(arg, "expected type to be a string")
	}
	switch note := table.RawGetString("note").(type) {
	case *lua.LNilType:
	case lua.LString:
		text := string(note)
		changes.Note = &text
	default:
		L.ArgError(arg, "expected note to be a string")
	}
	switch raw := table.RawGetString("color").(type) {
	case *lua.LNilType:
	case lua.LString:
		color, err := ParseAnnotationColor(string(raw), cmp.Or(changes.Type, "highlight"))
		if err != nil {
			L.ArgError(arg, err.Error())
		}
		changes.Color = &color
	default:
		L.ArgError(arg, "expected color to be a string")
	}
	return changes
}

// luaRects reads a list of rectangles, as a selection's quads are, of the
// argument at arg.
func luaRects(L *lua.LState, arg int, value lua.LValue) []DocumentRect {
	list, ok := value.(*lua.LTable)
	if !ok || list.Len() == 0 {
		L.ArgError(arg, "expected quads, a list of rectangles")
	}
	rects := make([]DocumentRect, list.Len())
	for i := range rects {
		rect, ok := list.RawGetInt(i + 1).(*lua.LTable)
		if !ok {
			L.ArgError(arg, "expected quads, a list of rectangles")
		}
		for key, side := range map[string]*float64{"x0": &rects[i].X0, "y0": &rects[i].Y0, "x1": &rects[i].X1, "y1": &rects[i].Y1} {
			n, ok := rect.RawGetString(key).(lua.LNumber)
			if !ok {
				L.ArgError(arg, "expected each of quads to have x0, y0, x1 and y1")
			}
			*side = float64(n)
		}
	}
	return rects
}

func newLuaPluginDocument(L *lua.LState, instance *pluginInstance) *lua.LTable {
	document := L.NewTable()
	host := func() any { return instance.runtime.documentHost() }
	r, owner := instance.runtime, instance.manifest.ID
	L.SetField(document, "page_text", L.NewFunction(luaPageTextQuery(r, owner, "document.page_text", 2, host)))
	L.SetField(document, "page_links", L.NewFunction(luaPageLinksQuery(r, owner, "document.page_links", 2, host)))
	return document
}

// luaPageTextQuery and luaPageLinksQuery read a page's text and links on
// an operation of owner's, page and callback at arg and arg+1, of the
// document host gives as they are called: plugin.document's, or a
// background document's.
func luaPageTextQuery(r *Runtime, owner, name string, arg int, host func() any) lua.LGFunction {
	return func(L *lua.LState) int {
		page := L.CheckInt(arg)
		callback, ok := L.Get(arg + 1).(*lua.LFunction)
		if !ok {
			L.RaiseError("%s: expected callback", name)
		}
		h, ok := host().(DocumentPageTextHost)
		if !ok {
			L.RaiseError("%s: viewer host unavailable", name)
		}
		id := r.startPluginOperation(owner, name, callback, func(ctx context.Context) map[string]any {
			if err := ctx.Err(); err != nil {
				return operationError(err)
			}
			text, err := h.PageText(page)
			if err != nil {
				return operationError(err)
			}
			return map[string]any{"success": true, "error": "", "page": page, "text": text}
		})
		L.Push(newPluginOperationHandle(L, r, id))
		return 1
	}
}

func luaPageLinksQuery(r *Runtime, owner, name string, arg int, host func() any) lua.LGFunction {
	return func(L *lua.LState) int {
		page := L.CheckInt(arg)
		callback, ok := L.Get(arg + 1).(*lua.LFunction)
		if !ok {
			L.RaiseError("%s: expected callback", name)
		}
		h, ok := host().(DocumentPageLinksHost)
		if !ok {
			L.RaiseError("%s: viewer host unavailable", name)
		}
		id := r.startPluginOperation(owner, name, callback, func(ctx context.Context) map[string]any {
			if err := ctx.Err(); err != nil {
				return operationError(err)
			}
			links, err := h.PageLinks(page)
			if err != nil {
				return operationError(err)
			}
			values := make([]map[string]any, len(links))
			for i, link := range links {
				values[i] = pageLinkMap(link)
			}
			return map[string]any{"success": true, "error": "", "page": page, "links": values}
		})
		L.Push(newPluginOperationHandle(L, r, id))
		return 1
	}
}

func luaDocumentMetadata(L *lua.LState, value DocumentMetadata) *lua.LTable {
	return luaTableFromMap(L, map[string]any{"format": value.Format, "encryption": value.Encryption, "title": value.Title, "author": value.Author, "subject": value.Subject, "keywords": value.Keywords, "creator": value.Creator, "producer": value.Producer, "creation_date": value.CreationDate, "modification_date": value.ModificationDate})
}

func luaOutlineItems(L *lua.LState, items []DocumentOutlineItem) *lua.LTable {
	table := L.NewTable()
	for _, item := range items {
		value := luaTableFromMap(L, map[string]any{"title": item.Title, "uri": item.URI, "external": item.External, "page": item.Page})
		setOptionalNumber(L, value, "x", item.X)
		setOptionalNumber(L, value, "y", item.Y)
		L.SetField(value, "children", luaOutlineItems(L, item.Children))
		table.Append(value)
	}
	return table
}

func luaDocumentSelection(L *lua.LState, value DocumentSelection) *lua.LTable {
	pages := make([]any, len(value.Pages))
	for i, page := range value.Pages {
		pages[i] = map[string]any{"page": page.Page, "quads": rectMaps(page.Quads)}
	}
	return luaTableFromMap(L, map[string]any{"active": value.Active, "text": value.Text, "pages": pages})
}

func luaPageInfo(L *lua.LState, value DocumentPageInfo) *lua.LTable {
	return luaTableFromMap(L, map[string]any{"page": value.Page, "label": value.Label, "width": value.Width, "height": value.Height, "bounds": rectMap(value.Bounds)})
}

func pageLinkMap(value DocumentPageLink) map[string]any {
	result := map[string]any{"bounds": rectMap(value.Bounds), "uri": value.URI, "external": value.External, "page": value.Page}
	if value.X != nil {
		result["x"] = *value.X
	}
	if value.Y != nil {
		result["y"] = *value.Y
	}
	return result
}

func rectMaps(rects []DocumentRect) []any {
	values := make([]any, len(rects))
	for i, rect := range rects {
		values[i] = rectMap(rect)
	}
	return values
}

func rectMap(value DocumentRect) map[string]any {
	return map[string]any{"x0": value.X0, "y0": value.Y0, "x1": value.X1, "y1": value.Y1}
}

func setOptionalNumber(L *lua.LState, table *lua.LTable, key string, value *float64) {
	if value != nil {
		L.SetField(table, key, lua.LNumber(*value))
	}
}
