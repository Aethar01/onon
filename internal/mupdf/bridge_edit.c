#include "mupdf_bridge_internal.h"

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

/* Adds a highlight annotation covering quads, in page coordinates. */
int onon_add_highlight(onon_doc *handle, int page_number, const onon_quad *quads, int count, const float *rgb, char **err) {
	pdf_document *pdf = NULL;
	pdf_annot *annot = NULL;
	fz_quad *fq = NULL;
	*err = NULL;
	fz_var(pdf);
	fz_var(annot);
	fz_var(fq);
	fz_try(handle->ctx) {
		pdf = onon_begin_edit(handle, "Highlight");
		pdf_page *page = pdf_page_from_fz_page(handle->ctx, onon_page_entry_for(handle, page_number)->page);
		if (page == NULL) {
			fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "only PDF pages can be annotated");
		}
		fq = fz_malloc_array(handle->ctx, count, fz_quad);
		for (int i = 0; i < count; i++) {
			fq[i] = fz_make_quad(quads[i].ul.x, quads[i].ul.y, quads[i].ur.x, quads[i].ur.y, quads[i].ll.x, quads[i].ll.y, quads[i].lr.x, quads[i].lr.y);
		}
		annot = pdf_create_annot(handle->ctx, page, PDF_ANNOT_HIGHLIGHT);
		pdf_set_annot_color(handle->ctx, annot, 3, rgb);
		pdf_set_annot_quad_points(handle->ctx, annot, count, fq);
		pdf_update_annot(handle->ctx, annot);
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

static int onon_annot_contains(fz_context *ctx, pdf_annot *annot, fz_point p) {
	if (pdf_annot_has_quad_points(ctx, annot)) {
		int n = pdf_annot_quad_point_count(ctx, annot);
		for (int i = 0; i < n; i++) {
			if (fz_is_point_inside_rect(p, fz_rect_from_quad(pdf_annot_quad_point(ctx, annot, i)))) {
				return 1;
			}
		}
		return 0;
	}
	return fz_is_point_inside_rect(p, pdf_bound_annot(ctx, annot));
}

/* Finds the topmost annotation under a point, reporting its index among the
 * page's annotations (-1 if none) and a malloc'd name of its type. */
int onon_annot_at(onon_doc *handle, int page_number, float x, float y, int *index, char **type, char **err) {
	*index = -1;
	*type = NULL;
	*err = NULL;
	fz_try(handle->ctx) {
		pdf_page *page = pdf_page_from_fz_page(handle->ctx, onon_page_entry_for(handle, page_number)->page);
		fz_point p = fz_make_point(x, y);
		int i = 0;
		for (pdf_annot *a = page ? pdf_first_annot(handle->ctx, page) : NULL; a != NULL; a = pdf_next_annot(handle->ctx, a), i++) {
			enum pdf_annot_type t = pdf_annot_type(handle->ctx, a);
			if (t != PDF_ANNOT_POPUP && t != PDF_ANNOT_LINK && onon_annot_contains(handle->ctx, a, p)) {
				*index = i; /* later annotations draw on top */
				free(*type);
				*type = onon_dup_string_or_throw(handle->ctx, pdf_string_from_annot_type(handle->ctx, t));
			}
		}
	} fz_catch(handle->ctx) {
		free(*type);
		*type = NULL;
		*index = -1;
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Deletes the index-th annotation of a page, or recolours it when rgb is
 * given. */
int onon_edit_annot(onon_doc *handle, int page_number, int index, const float *rgb, char **err) {
	pdf_document *pdf = NULL;
	*err = NULL;
	fz_var(pdf);
	fz_try(handle->ctx) {
		pdf = onon_begin_edit(handle, rgb ? "Recolour annotation" : "Delete annotation");
		pdf_page *page = pdf_page_from_fz_page(handle->ctx, onon_page_entry_for(handle, page_number)->page);
		pdf_annot *annot = page ? pdf_first_annot(handle->ctx, page) : NULL;
		for (int i = 0; annot != NULL && i < index; i++) {
			annot = pdf_next_annot(handle->ctx, annot);
		}
		if (annot == NULL) {
			fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "no such annotation");
		}
		if (rgb) {
			pdf_set_annot_color(handle->ctx, annot, 3, rgb);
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
 * type, read-only flag, bounds and value. */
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

/* Edits a form widget: sets a text or choice value, or toggles a check box
 * or radio button when value is NULL, then refreshes the page. */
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
		onon_invalidate_page(handle, page_number);
	} fz_catch(handle->ctx) {
		onon_abandon_edit(handle, pdf);
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Undoes (or redoes) the last edit. Which pages it touched is unknown, so
 * every cached page is reloaded. */
int onon_undo(onon_doc *handle, int redo, char **err) {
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
		for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
			onon_clear_page_entry(handle->ctx, &handle->pages[i]);
		}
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

