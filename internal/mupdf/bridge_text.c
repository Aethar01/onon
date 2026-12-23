#include "mupdf_bridge_internal.h"

typedef struct {
	onon_search_hit *hits;
	int hit_count;
	int hit_cap;
} onon_search_builder;


static void onon_free_search_builder(onon_search_builder *builder) {
	if (builder == NULL) {
		return;
	}
	for (int i = 0; i < builder->hit_count; i++) {
		free(builder->hits[i].quads);
	}
	free(builder->hits);
	builder->hits = NULL;
	builder->hit_count = 0;
	builder->hit_cap = 0;
}

static int onon_collect_search_hit(fz_context *ctx, void *opaque, int num_quads, fz_quad *hit_bbox) {
	onon_search_builder *builder = (onon_search_builder *)opaque;
	onon_search_hit *hits = NULL;
	onon_quad *quads = NULL;
	if (num_quads <= 0) {
		return 0;
	}
	if (builder->hit_count == builder->hit_cap) {
		int next_cap = builder->hit_cap == 0 ? 8 : builder->hit_cap * 2;
		hits = (onon_search_hit *)realloc(builder->hits, sizeof(onon_search_hit) * next_cap);
		if (hits == NULL) {
			fz_throw(ctx, FZ_ERROR_SYSTEM, "realloc failed");
		}
		builder->hits = hits;
		builder->hit_cap = next_cap;
	}
	quads = (onon_quad *)malloc(sizeof(onon_quad) * num_quads);
	if (quads == NULL) {
		fz_throw(ctx, FZ_ERROR_SYSTEM, "malloc failed");
	}
	for (int i = 0; i < num_quads; i++) {
		onon_copy_quad(&quads[i], &hit_bbox[i]);
	}
	builder->hits[builder->hit_count].quads = quads;
	builder->hits[builder->hit_count].quad_count = num_quads;
	builder->hit_count++;
	return 0;
}

/* Reads a display list's text on the renderer's context, consuming the
 * caller's reference to list. The caller frees it with onon_drop_text_page. */
int onon_display_list_text(onon_renderer *renderer, fz_display_list *list, fz_stext_page **out, char **err) {
	fz_context *ctx = renderer->ctx;
	*err = NULL;
	*out = NULL;
	fz_try(ctx) {
		*out = fz_new_stext_page_from_display_list(ctx, list, NULL);
	} fz_always(ctx) {
		fz_drop_display_list(ctx, list);
	} fz_catch(ctx) {
		*err = onon_dup_string(fz_caught_message(ctx));
		return 0;
	}
	return 1;
}

void onon_drop_text_page(onon_renderer *renderer, fz_stext_page *text) {
	fz_drop_stext_page(renderer->ctx, text);
}

int onon_search_text_page(onon_renderer *renderer, fz_stext_page *text, const char *needle, onon_search_result *out, char **err) {
	fz_context *ctx = renderer->ctx;
	onon_search_builder builder = { 0 };
	*err = NULL;
	out->hits = NULL;
	out->hit_count = 0;
	fz_try(ctx) {
		fz_search_stext_page_cb(ctx, text, needle, onon_collect_search_hit, &builder);
		out->hits = builder.hits;
		out->hit_count = builder.hit_count;
	} fz_catch(ctx) {
		onon_free_search_builder(&builder);
		*err = onon_dup_string(fz_caught_message(ctx));
		return 0;
	}
	return 1;
}

void onon_free_search_result(onon_search_result *result) {
	if (result == NULL) {
		return;
	}
	for (int i = 0; i < result->hit_count; i++) {
		free(result->hits[i].quads);
	}
	free(result->hits);
	result->hits = NULL;
	result->hit_count = 0;
}

typedef struct {
	fz_point p1;
	fz_point hdir;
	float length;
	float tangent;
} onon_selection_line;

static float onon_selection_dot(fz_point a, fz_point b) {
	return a.x * b.x + a.y * b.y;
}

static fz_point onon_selection_sub(fz_point a, fz_point b) {
	fz_point out = { a.x - b.x, a.y - b.y };
	return out;
}

static int onon_selection_find_line(fz_stext_page *text, fz_point point, onon_selection_line *out) {
	fz_stext_block *block;
	fz_stext_line *line;
	int found = 0;
	float best_horizontal = INFINITY;
	float best_perpendicular = INFINITY;

	for (block = text->first_block; block != NULL; block = block->next) {
		if (block->type != FZ_STEXT_BLOCK_TEXT) {
			continue;
		}
		for (line = block->u.t.first_line; line != NULL; line = line->next) {
			fz_point p1;
			fz_point p2;
			fz_point delta;
			fz_point hdir;
			fz_point vdir;
			float length;
			float tangent;
			float horizontal_distance;
			float perpendicular_distance;

			if (line->first_char == NULL || line->last_char == NULL) {
				continue;
			}

			hdir = line->dir;
			vdir.x = -hdir.y;
			vdir.y = hdir.x;
			p1.x = (line->first_char->quad.ll.x + line->first_char->quad.ul.x) / 2;
			p1.y = (line->first_char->quad.ll.y + line->first_char->quad.ul.y) / 2;
			p2.x = (line->last_char->quad.lr.x + line->last_char->quad.ur.x) / 2;
			p2.y = (line->last_char->quad.lr.y + line->last_char->quad.ur.y) / 2;
			delta = onon_selection_sub(p2, p1);
			length = onon_selection_dot(delta, hdir);
			if (length <= 0.01f) {
				continue;
			}

			delta = onon_selection_sub(point, p1);
			tangent = onon_selection_dot(delta, hdir);
			perpendicular_distance = fabsf(onon_selection_dot(delta, vdir));
			if (tangent < 0) {
				horizontal_distance = -tangent;
			} else if (tangent > length) {
				horizontal_distance = tangent - length;
			} else {
				horizontal_distance = 0;
			}

			if (!found || horizontal_distance < best_horizontal ||
				(horizontal_distance == best_horizontal && perpendicular_distance < best_perpendicular)) {
				found = 1;
				best_horizontal = horizontal_distance;
				best_perpendicular = perpendicular_distance;
				out->p1 = p1;
				out->hdir = hdir;
				out->length = length;
				out->tangent = tangent;
			}
		}
	}

	return found;
}

static fz_point onon_selection_normalize_point(fz_stext_page *text, fz_point point) {
	onon_selection_line candidate;
	float tangent;
	const float edge_epsilon = 0.01f;

	if (!onon_selection_find_line(text, point, &candidate)) {
		return point;
	}

	tangent = candidate.tangent;
	if (tangent < edge_epsilon) {
		tangent = edge_epsilon;
	} else if (tangent > candidate.length - edge_epsilon) {
		tangent = candidate.length - edge_epsilon;
	}

	point.x = candidate.p1.x + candidate.hdir.x * tangent;
	point.y = candidate.p1.y + candidate.hdir.y * tangent;
	return point;
}

/* mode is an fz_select_mode: characters, or whole words or lines. */
int onon_extract_selection(onon_doc *handle, int page_number, float ax, float ay, float bx, float by, int mode, int with_text, onon_selection *out, char **err) {
	fz_stext_page *text = NULL;
	fz_point a = { ax, ay };
	fz_point b = { bx, by };
	char *copied = NULL;
	fz_quad *quads = NULL;
	onon_quad *heap_quads = NULL;
	int count = 0;
	int cap = 64;
	*err = NULL;
	out->text = NULL;
	out->quads = NULL;
	out->quad_count = 0;
	fz_var(copied);
	fz_var(quads);
	fz_var(heap_quads);
	fz_try(handle->ctx) {
		/* Cached, since selection is re-extracted on every pointer move. */
		text = onon_entry_text(handle, onon_page_entry_for(handle, page_number));
		a = onon_selection_normalize_point(text, a);
		b = onon_selection_normalize_point(text, b);
		if (mode != FZ_SELECT_CHARS) {
			fz_snap_selection(handle->ctx, text, &a, &b, mode);
		}
		if (with_text) {
			copied = fz_copy_selection(handle->ctx, text, a, b, 0);
		}
		quads = fz_malloc_array(handle->ctx, cap, fz_quad);
		for (;;) {
			count = fz_highlight_selection(handle->ctx, text, a, b, quads, cap);
			if (count < cap || cap > INT_MAX / 2) {
				break;
			}
			cap *= 2;
			quads = fz_realloc_array(handle->ctx, quads, cap, fz_quad);
		}
		if (count > cap) {
			count = cap;
		}
		if (count > 0) {
			heap_quads = (onon_quad *)malloc(sizeof(onon_quad) * count);
			if (heap_quads == NULL) {
				fz_throw(handle->ctx, FZ_ERROR_SYSTEM, "malloc failed");
			}
			for (int i = 0; i < count; i++) {
				onon_copy_quad(&heap_quads[i], &quads[i]);
			}
		}
		out->text = copied;
		out->quads = heap_quads;
		out->quad_count = count;
		copied = NULL;
		heap_quads = NULL;
	} fz_always(handle->ctx) {
		if (quads != NULL) {
			fz_free(handle->ctx, quads);
		}
	} fz_catch(handle->ctx) {
		if (copied != NULL) {
			fz_free(handle->ctx, copied);
		}
		free(heap_quads);
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Lines that are only digits, such as page numbers. */
static int onon_line_is_number(fz_stext_line *line) {
	for (fz_stext_char *ch = line->first_char; ch != NULL; ch = ch->next) {
		if (ch->c != ' ' && (ch->c < '0' || ch->c > '9')) {
			return 0;
		}
	}
	return 1;
}

/* Finds where a page's text starts and ends in reading order: the left edge
 * of its first character and the right edge of its last, skipping rotated
 * lines such as margin stamps and page numbers. found is 0 for a page
 * without such text. */
int onon_page_text_ends(onon_doc *handle, int page_number, onon_point *start, onon_point *end, int *found, char **err) {
	*found = 0;
	*err = NULL;
	fz_try(handle->ctx) {
		fz_stext_page *text = onon_entry_text(handle, onon_page_entry_for(handle, page_number));
		for (fz_stext_block *block = text->first_block; block != NULL; block = block->next) {
			if (block->type != FZ_STEXT_BLOCK_TEXT) {
				continue;
			}
			for (fz_stext_line *line = block->u.t.first_line; line != NULL; line = line->next) {
				if (line->first_char == NULL || fabsf(line->dir.y) > 0.1f || onon_line_is_number(line)) {
					continue;
				}
				fz_quad first = line->first_char->quad, last = line->last_char->quad;
				if (!*found) {
					start->x = (first.ul.x + first.ll.x) / 2;
					start->y = (first.ul.y + first.ll.y) / 2;
					*found = 1;
				}
				end->x = (last.ur.x + last.lr.x) / 2;
				end->y = (last.ur.y + last.lr.y) / 2;
			}
		}
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_selection(onon_doc *handle, onon_selection *sel) {
	if (sel == NULL) {
		return;
	}
	if (sel->text != NULL) {
		fz_free(handle->ctx, sel->text);
		sel->text = NULL;
	}
	free(sel->quads);
	sel->quads = NULL;
	sel->quad_count = 0;
}

int onon_extract_page_text(onon_doc *handle, int page_number, char **out, char **err) {
	fz_page *page = NULL;
	fz_stext_page *text = NULL;
	fz_rect bounds = fz_empty_rect;
	fz_point a;
	fz_point b;
	onon_page_entry *cached = onon_find_cached_page(handle, page_number);
	*out = NULL;
	*err = NULL;
	fz_var(page);
	fz_var(text);
	fz_try(handle->ctx) {
		if (cached != NULL && cached->page != NULL && cached->text != NULL) {
			bounds = fz_bound_page(handle->ctx, cached->page);
			a.x = bounds.x0;
			a.y = bounds.y0;
			b.x = bounds.x1;
			b.y = bounds.y1;
			*out = fz_copy_selection(handle->ctx, cached->text, a, b, 0);
		} else {
			page = fz_load_page(handle->ctx, handle->doc, page_number);
			bounds = fz_bound_page(handle->ctx, page);
			text = fz_new_stext_page_from_page(handle->ctx, page, NULL);
			a.x = bounds.x0;
			a.y = bounds.y0;
			b.x = bounds.x1;
			b.y = bounds.y1;
			*out = fz_copy_selection(handle->ctx, text, a, b, 0);
		}
	} fz_always(handle->ctx) {
		if (text != NULL) {
			fz_drop_stext_page(handle->ctx, text);
		}
		if (page != NULL) {
			fz_drop_page(handle->ctx, page);
		}
	} fz_catch(handle->ctx) {
		if (*out != NULL) {
			fz_free(handle->ctx, *out);
			*out = NULL;
		}
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_text(onon_doc *handle, char *text) {
	if (text != NULL) {
		fz_free(handle->ctx, text);
	}
}

int onon_text_page_chars(onon_renderer *renderer, fz_stext_page *text, onon_char_result *out, char **err) {
	fz_context *ctx = renderer->ctx;
	onon_char *chars = NULL;
	int count = 0;
	int cap = 0;
	*err = NULL;
	out->chars = NULL;
	out->char_count = 0;
	fz_var(chars);
	fz_var(count);
	fz_var(cap);
	fz_try(ctx) {
		int block_index = 0;
		int line_index = 0;
		for (fz_stext_block *block = text->first_block; block != NULL; block = block->next) {
			if (block->type != FZ_STEXT_BLOCK_TEXT) {
				continue;
			}
			for (fz_stext_line *line = block->u.t.first_line; line != NULL; line = line->next) {
				for (fz_stext_char *ch = line->first_char; ch != NULL; ch = ch->next) {
					if (count == cap) {
						int next_cap = cap == 0 ? 256 : cap * 2;
						onon_char *next = (onon_char *)realloc(chars, sizeof(onon_char) * next_cap);
						if (next == NULL) {
							fz_throw(ctx, FZ_ERROR_SYSTEM, "realloc failed");
						}
						chars = next;
						cap = next_cap;
					}
					chars[count].c = ch->c;
					chars[count].line = line_index;
					chars[count].block = block_index;
					onon_copy_quad(&chars[count].quad, &ch->quad);
					count++;
				}
				line_index++;
			}
			block_index++;
		}
		out->chars = chars;
		out->char_count = count;
		chars = NULL;
	} fz_catch(ctx) {
		free(chars);
		*err = onon_dup_string(fz_caught_message(ctx));
		return 0;
	}
	return 1;
}

void onon_free_char_result(onon_char_result *result) {
	if (result == NULL) {
		return;
	}
	free(result->chars);
	result->chars = NULL;
	result->char_count = 0;
}
