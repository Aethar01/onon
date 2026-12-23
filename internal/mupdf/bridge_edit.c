#include "mupdf_bridge_internal.h"

#include <time.h>

/* Each edit runs as one journal operation, so it can be undone. */
static pdf_document *onon_begin_edit(onon_doc *handle, const char *name) {
	pdf_document *pdf = pdf_specifics(handle->ctx, handle->doc);
	if (pdf == NULL) {
		fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "only PDF documents can be edited");
	}
	pdf_begin_operation(handle->ctx, pdf, name);
	return pdf;
}

static void onon_abandon_edit(onon_doc *handle, pdf_document *pdf) {
	if (pdf != NULL) {
		fz_try(handle->ctx) {
			pdf_abandon_operation(handle->ctx, pdf);
		} fz_catch(handle->ctx) {
		}
	}
}

/* An annotation goes by its object's number, which stays its own as others
 * come and go and through saving. One written inside its page rather than as
 * an object has none, and goes by its place there, below zero. */
static int onon_annot_id(fz_context *ctx, pdf_annot *annot, int index) {
	int num = pdf_to_num(ctx, pdf_annot_obj(ctx, annot));
	return num > 0 ? num : -1 - index;
}

static pdf_page *onon_pdf_page(onon_doc *handle, int page_number) {
	pdf_page *page = pdf_page_from_fz_page(handle->ctx, onon_page_entry_for(handle, page_number)->page);
	if (page == NULL) {
		fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "only PDF pages can be annotated");
	}
	return page;
}

/* Adds an annotation of a type covering quads, in page coordinates, or for a
 * note's icon in the first of them, with contents as its note if given,
 * reporting its id. */
int onon_add_annot(onon_doc *handle, int page_number, int type, const onon_quad *quads, int count, const float *rgb, const char *contents, int *id, char **err) {
	pdf_document *pdf = NULL;
	pdf_annot *annot = NULL;
	fz_quad *fq = NULL;
	*err = NULL;
	fz_var(pdf);
	fz_var(annot);
	fz_var(fq);
	fz_try(handle->ctx) {
		int64_t now = (int64_t)time(NULL);
		int index = 0;
		pdf = onon_begin_edit(handle, "Annotate");
		pdf_page *page = onon_pdf_page(handle, page_number);
		fq = fz_malloc_array(handle->ctx, count, fz_quad);
		for (int i = 0; i < count; i++) {
			fq[i] = fz_make_quad(quads[i].ul.x, quads[i].ul.y, quads[i].ur.x, quads[i].ur.y, quads[i].ll.x, quads[i].ll.y, quads[i].lr.x, quads[i].lr.y);
		}
		for (pdf_annot *a = pdf_first_annot(handle->ctx, page); a != NULL; a = pdf_next_annot(handle->ctx, a)) {
			index++;
		}
		annot = pdf_create_annot(handle->ctx, page, (enum pdf_annot_type)type);
		pdf_set_annot_color(handle->ctx, annot, 3, rgb);
		if (pdf_annot_has_quad_points(handle->ctx, annot)) {
			pdf_set_annot_quad_points(handle->ctx, annot, count, fq);
		} else {
			pdf_set_annot_rect(handle->ctx, annot, fz_rect_from_quad(fq[0]));
		}
		if (contents != NULL && contents[0] != '\0') {
			pdf_set_annot_contents(handle->ctx, annot, contents);
		}
		pdf_set_annot_creation_date(handle->ctx, annot, now);
		pdf_set_annot_modification_date(handle->ctx, annot, now);
		pdf_update_annot(handle->ctx, annot);
		*id = onon_annot_id(handle->ctx, annot, index);
		pdf_end_operation(handle->ctx, pdf);
		pdf = NULL;
		onon_invalidate_page(handle, page_number);
	} fz_always(handle->ctx) {
		pdf_drop_annot(handle->ctx, annot);
		fz_free(handle->ctx, fq);
	} fz_catch(handle->ctx) {
		onon_abandon_edit(handle, pdf);
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

static void onon_annot_rgb(fz_context *ctx, pdf_annot *annot, onon_annot *out) {
	int n = 0;
	float c[4] = { 0 };
	pdf_annot_color(ctx, annot, &n, c);
	out->has_color = n > 0;
	for (int i = 0; i < 3; i++) {
		out->rgb[i] = n == 1 ? c[0] : n == 3 ? c[i] : fz_max(0, 1 - c[i] - c[3]);
	}
}

/* Reads the annotations of a page in the order they are drawn, but for links,
 * popups and form fields. A page not kept is read without keeping it, so that
 * reading every page's leaves the kept ones be. */
int onon_page_annots(onon_doc *handle, int page_number, onon_annot_result *out, char **err) {
	fz_page *loaded = NULL;
	*err = NULL;
	memset(out, 0, sizeof(*out));
	fz_var(loaded);
	fz_try(handle->ctx) {
		fz_context *ctx = handle->ctx;
		onon_page_entry *entry = onon_find_cached_page(handle, page_number);
		fz_page *fzpage = entry ? entry->page : NULL;
		if (fzpage == NULL && pdf_specifics(ctx, handle->doc) != NULL) {
			fzpage = loaded = fz_load_page(ctx, handle->doc, page_number);
		}
		pdf_page *page = pdf_page_from_fz_page(ctx, fzpage);
		int total = 0, index = 0;
		for (pdf_annot *a = page ? pdf_first_annot(ctx, page) : NULL; a != NULL; a = pdf_next_annot(ctx, a)) {
			total++;
		}
		if (total > 0) {
			out->annots = (onon_annot *)calloc((size_t)total, sizeof(onon_annot));
			if (out->annots == NULL) {
				fz_throw(ctx, FZ_ERROR_SYSTEM, "calloc failed");
			}
		}
		for (pdf_annot *a = page ? pdf_first_annot(ctx, page) : NULL; a != NULL; a = pdf_next_annot(ctx, a), index++) {
			enum pdf_annot_type type = pdf_annot_type(ctx, a);
			if (type == PDF_ANNOT_POPUP || type == PDF_ANNOT_LINK || type == PDF_ANNOT_WIDGET) {
				continue;
			}
			onon_annot *item = &out->annots[out->count++];
			fz_rect r = pdf_bound_annot(ctx, a);
			item->id = onon_annot_id(ctx, a, index);
			item->type = type;
			item->rect.x0 = r.x0;
			item->rect.y0 = r.y0;
			item->rect.x1 = r.x1;
			item->rect.y1 = r.y1;
			item->type_name = onon_dup_string_or_throw(ctx, pdf_string_from_annot_type(ctx, type));
			item->contents = onon_dup_string_or_throw(ctx, pdf_annot_contents(ctx, a));
			if (pdf_annot_has_author(ctx, a)) {
				item->author = onon_dup_string_or_throw(ctx, pdf_annot_author(ctx, a));
			}
			item->modified = pdf_annot_modification_date(ctx, a);
			item->hidden = (pdf_annot_flags(ctx, a) & (PDF_ANNOT_IS_HIDDEN | PDF_ANNOT_IS_NO_VIEW)) != 0;
			onon_annot_rgb(ctx, a, item);
			if (pdf_annot_has_quad_points(ctx, a)) {
				int n = pdf_annot_quad_point_count(ctx, a);
				item->quads = n > 0 ? (onon_quad *)calloc((size_t)n, sizeof(onon_quad)) : NULL;
				if (n > 0 && item->quads == NULL) {
					fz_throw(ctx, FZ_ERROR_SYSTEM, "calloc failed");
				}
				for (int i = 0; i < n; i++) {
					fz_quad q = pdf_annot_quad_point(ctx, a, i);
					onon_copy_quad(&item->quads[i], &q);
				}
				item->quad_count = n;
			}
		}
	} fz_always(handle->ctx) {
		fz_drop_page(handle->ctx, loaded);
	} fz_catch(handle->ctx) {
		onon_free_annots(out);
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_annots(onon_annot_result *result) {
	for (int i = 0; i < result->count; i++) {
		free(result->annots[i].type_name);
		free(result->annots[i].contents);
		free(result->annots[i].author);
		free(result->annots[i].quads);
	}
	free(result->annots);
	memset(result, 0, sizeof(*result));
}

/* Gives a page's annotation a type unless that is below zero, a colour and a
 * note, or deletes it given none of them. Only one that marks text can be
 * given a type, that of another way to mark it. */
int onon_edit_annot(onon_doc *handle, int page_number, int id, int type, const float *rgb, const char *contents, char **err) {
	pdf_document *pdf = NULL;
	*err = NULL;
	fz_var(pdf);
	fz_try(handle->ctx) {
		int index = 0;
		int edit = type >= 0 || rgb || contents;
		pdf = onon_begin_edit(handle, edit ? "Edit annotation" : "Delete annotation");
		pdf_page *page = onon_pdf_page(handle, page_number);
		pdf_annot *annot = pdf_first_annot(handle->ctx, page);
		while (annot != NULL && onon_annot_id(handle->ctx, annot, index) != id) {
			annot = pdf_next_annot(handle->ctx, annot);
			index++;
		}
		if (annot == NULL) {
			fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "no such annotation");
		}
		if (edit) {
			if (type >= 0) {
				if (!pdf_annot_has_quad_points(handle->ctx, annot)) {
					fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "it marks no text");
				}
				pdf_dict_put_name(handle->ctx, pdf_annot_obj(handle->ctx, annot), PDF_NAME(Subtype), pdf_string_from_annot_type(handle->ctx, type));
				pdf_annot_request_resynthesis(handle->ctx, annot);
			}
			if (rgb) {
				pdf_set_annot_color(handle->ctx, annot, 3, rgb);
			}
			if (contents) {
				pdf_set_annot_contents(handle->ctx, annot, contents);
			}
			pdf_set_annot_modification_date(handle->ctx, annot, (int64_t)time(NULL));
			pdf_update_annot(handle->ctx, annot);
		} else {
			pdf_delete_annot(handle->ctx, page, annot);
		}
		pdf_end_operation(handle->ctx, pdf);
		pdf = NULL;
		onon_invalidate_page(handle, page_number);
	} fz_catch(handle->ctx) {
		onon_abandon_edit(handle, pdf);
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Returns the index-th form widget of a PDF page, or NULL. The widget is
 * borrowed from the page. */
static pdf_annot *onon_widget(onon_doc *handle, int page_number, int index, pdf_page **page_out) {
	pdf_page *page = pdf_page_from_fz_page(handle->ctx, onon_page_entry_for(handle, page_number)->page);
	pdf_annot *widget = page ? pdf_first_widget(handle->ctx, page) : NULL;
	for (int i = 0; widget != NULL && i < index; i++) {
		widget = pdf_next_widget(handle->ctx, widget);
	}
	if (widget == NULL) {
		fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "no such form field");
	}
	*page_out = page;
	return widget;
}

/* Finds the form widget under a point, reporting its index (-1 if none),
 * type, flags, bounds and value. */
int onon_widget_at(onon_doc *handle, int page_number, float x, float y, onon_widget_info *out, char **err) {
	*err = NULL;
	memset(out, 0, sizeof(*out));
	out->index = -1;
	fz_try(handle->ctx) {
		pdf_page *page = pdf_page_from_fz_page(handle->ctx, onon_page_entry_for(handle, page_number)->page);
		int i = 0;
		for (pdf_annot *w = page ? pdf_first_widget(handle->ctx, page) : NULL; w != NULL; w = pdf_next_widget(handle->ctx, w), i++) {
			fz_rect r = pdf_bound_widget(handle->ctx, w);
			if (x >= r.x0 && x <= r.x1 && y >= r.y0 && y <= r.y1) {
				out->index = i;
				out->type = pdf_widget_type(handle->ctx, w);
				out->readonly = pdf_widget_is_readonly(handle->ctx, w);
				out->multiline = out->type == PDF_WIDGET_TYPE_TEXT && (pdf_annot_field_flags(handle->ctx, w) & PDF_TX_FIELD_IS_MULTILINE) != 0;
				out->rect.x0 = r.x0;
				out->rect.y0 = r.y0;
				out->rect.x1 = r.x1;
				out->rect.y1 = r.y1;
				out->value = onon_dup_string_or_throw(handle->ctx, pdf_annot_field_value(handle->ctx, w));
				break;
			}
		}
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Returns a choice widget's options as a malloc'd array of malloc'd strings. */
int onon_widget_options(onon_doc *handle, int page_number, int index, char ***out, int *count, char **err) {
	const char **opts = NULL;
	*out = NULL;
	*count = 0;
	*err = NULL;
	fz_var(opts);
	fz_try(handle->ctx) {
		pdf_page *page;
		pdf_annot *widget = onon_widget(handle, page_number, index, &page);
		int n = pdf_choice_widget_options(handle->ctx, widget, 0, NULL);
		if (n > 0) {
			opts = fz_malloc_array(handle->ctx, n, const char *);
			pdf_choice_widget_options(handle->ctx, widget, 0, opts);
			*out = (char **)calloc((size_t)n, sizeof(char *));
			if (*out == NULL) {
				fz_throw(handle->ctx, FZ_ERROR_SYSTEM, "calloc failed");
			}
			for (int i = 0; i < n; i++) {
				(*out)[i] = onon_dup_string_or_throw(handle->ctx, opts[i]);
				*count = i + 1;
			}
		}
	} fz_always(handle->ctx) {
		fz_free(handle->ctx, opts);
	} fz_catch(handle->ctx) {
		onon_free_strings(*out, *count);
		*out = NULL;
		*count = 0;
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_strings(char **values, int count) {
	for (int i = 0; values != NULL && i < count; i++) {
		free(values[i]);
	}
	free(values);
}

/* Reloads a page if it is kept, or every page kept when it is below zero. */
static void onon_reload_pages(onon_doc *handle, int page_number) {
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		if (page_number < 0 || handle->pages[i].number == page_number) {
			onon_clear_page_entry(handle->ctx, &handle->pages[i]);
		}
	}
}

/* Edits a form widget: sets a text or choice value, or toggles a check box
 * or radio button when value is NULL, then refreshes every page, as the field
 * can be on others too, or have others worked out from it. */
int onon_widget_edit(onon_doc *handle, int page_number, int index, const char *value, char **err) {
	pdf_document *pdf = NULL;
	*err = NULL;
	fz_var(pdf);
	fz_try(handle->ctx) {
		pdf_page *page;
		pdf = onon_begin_edit(handle, "Fill form field");
		pdf_annot *widget = onon_widget(handle, page_number, index, &page);
		switch (pdf_widget_type(handle->ctx, widget)) {
		case PDF_WIDGET_TYPE_TEXT:
			if (!pdf_set_text_field_value(handle->ctx, widget, value ? value : "")) {
				fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "value rejected by the form");
			}
			break;
		case PDF_WIDGET_TYPE_COMBOBOX:
		case PDF_WIDGET_TYPE_LISTBOX: {
			const char *opts[1] = { value ? value : "" };
			pdf_choice_widget_set_value(handle->ctx, widget, 1, opts);
			break;
		}
		case PDF_WIDGET_TYPE_CHECKBOX:
		case PDF_WIDGET_TYPE_RADIOBUTTON:
			pdf_toggle_widget(handle->ctx, widget);
			break;
		default:
			fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "this form field cannot be edited");
		}
		pdf_update_page(handle->ctx, page);
		pdf_end_operation(handle->ctx, pdf);
		pdf = NULL;
		onon_reload_pages(handle, -1);
	} fz_catch(handle->ctx) {
		onon_abandon_edit(handle, pdf);
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* How many edits have been made and not undone. */
int onon_edit_position(onon_doc *handle) {
	pdf_document *pdf = pdf_specifics(handle->ctx, handle->doc);
	int steps = 0, position = 0;
	if (pdf == NULL) {
		return 0;
	}
	fz_try(handle->ctx) {
		position = pdf_undoredo_state(handle->ctx, pdf, &steps);
	} fz_catch(handle->ctx) {
		position = 0;
	}
	return position;
}

/* Undoes (or redoes) the last edit and reloads the page it was to, or every
 * page kept when that is below zero, as an edit's page may be unknown. */
int onon_undo(onon_doc *handle, int redo, int page_number, char **err) {
	pdf_document *pdf = pdf_specifics(handle->ctx, handle->doc);
	*err = NULL;
	fz_try(handle->ctx) {
		if (pdf == NULL || !(redo ? pdf_can_redo(handle->ctx, pdf) : pdf_can_undo(handle->ctx, pdf))) {
			fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, redo ? "nothing to redo" : "nothing to undo");
		}
		if (redo) {
			pdf_redo(handle->ctx, pdf);
		} else {
			pdf_undo(handle->ctx, pdf);
		}
		onon_reload_pages(handle, page_number);
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

int onon_is_pdf(onon_doc *handle) {
	return pdf_specifics(handle->ctx, handle->doc) != NULL;
}

/* Saves a PDF to path, incrementally when asked and possible. Writing a
 * document over the file it reads from is only safe incrementally, which
 * the caller arranges. */
int onon_save(onon_doc *handle, const char *path, int incremental, char **err) {
	pdf_document *pdf = pdf_specifics(handle->ctx, handle->doc);
	*err = NULL;
	if (pdf == NULL) {
		*err = onon_dup_string("only PDF documents can be saved");
		return 0;
	}
	/* MuPDF takes any save, even of a copy, to settle the changes, yet writes
	 * the next incremental one after the file as it was opened, over what the
	 * last added. So the changes are kept as unsaved ones, for each save to
	 * write all of them, and for undo to find them where it left them. */
	int sections = pdf->num_incremental_sections;
	int64_t startxref = pdf->startxref;
	fz_try(handle->ctx) {
		pdf_write_options opts = pdf_default_write_options;
		opts.do_incremental = incremental;
		pdf_save_document(handle->ctx, pdf, path, &opts);
	} fz_always(handle->ctx) {
		pdf->num_incremental_sections = sections;
		pdf->startxref = startxref;
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

int onon_can_save_incrementally(onon_doc *handle) {
	pdf_document *pdf = pdf_specifics(handle->ctx, handle->doc);
	int ok = 0;
	if (pdf == NULL) {
		return 0;
	}
	fz_try(handle->ctx) {
		ok = pdf_can_be_saved_incrementally(handle->ctx, pdf);
	} fz_catch(handle->ctx) {
		ok = 0;
	}
	return ok;
}

