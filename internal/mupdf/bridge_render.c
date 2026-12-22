#include "mupdf_bridge_internal.h"

/* Returns a new reference to the page's cached display list, which the
 * caller passes to onon_render_display_list. */
int onon_page_display_list(onon_doc *handle, int page_number, fz_display_list **out, char **err) {
	*out = NULL;
	*err = NULL;
	fz_try(handle->ctx) {
		onon_page_entry *entry = onon_page_entry_for(handle, page_number);
		*out = fz_keep_display_list(handle->ctx, onon_entry_display_list(handle->ctx, entry));
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Returns a new reference to a display list of the page for reading its
 * text: the cached list when the page is cached, or else one built for
 * the call, leaving the page cache alone so that reading every page's text
 * does not evict the pages on screen. */
int onon_page_text_list(onon_doc *handle, int page_number, fz_display_list **out, char **err) {
	fz_page *page = NULL;
	*out = NULL;
	*err = NULL;
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		onon_page_entry *entry = &handle->pages[i];
		if (entry->number == page_number && entry->list != NULL) {
			*out = fz_keep_display_list(handle->ctx, entry->list);
			return 1;
		}
	}
	fz_var(page);
	fz_try(handle->ctx) {
		page = fz_load_page(handle->ctx, handle->doc, page_number);
		*out = fz_new_display_list_from_page(handle->ctx, page);
	} fz_always(handle->ctx) {
		fz_drop_page(handle->ctx, page);
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Must be called with the document lock held, since cloning reads the
 * document context. */
onon_renderer *onon_new_renderer(onon_doc *handle, char **err) {
	onon_renderer *renderer = (onon_renderer *)calloc(1, sizeof(onon_renderer));
	*err = NULL;
	if (renderer == NULL) {
		*err = onon_dup_string("calloc failed");
		return NULL;
	}
	renderer->ctx = fz_clone_context(handle->ctx);
	if (renderer->ctx == NULL) {
		free(renderer);
		*err = onon_dup_string("fz_clone_context failed");
		return NULL;
	}
	return renderer;
}

void onon_drop_renderer(onon_renderer *renderer) {
	if (renderer == NULL) {
		return;
	}
	fz_drop_context(renderer->ctx);
	free(renderer);
}

void onon_arm_renderer(onon_renderer *renderer) {
	if (renderer != NULL) {
		memset(&renderer->cookie, 0, sizeof(renderer->cookie));
		__atomic_store_n(&renderer->cookie.abort, 0, __ATOMIC_RELEASE);
	}
}

void onon_cancel_renderer(onon_renderer *renderer) {
	if (renderer != NULL) {
		__atomic_store_n(&renderer->cookie.abort, 1, __ATOMIC_RELAXED);
	}
}

/* Rasterises the part of a display list inside clip, in device pixels at
 * scale, into an RGBA buffer. Reuses reuse (capacity reuse_cap) when large
 * enough, otherwise frees reuse and allocates a new buffer. Consumes the
 * caller's reference to list. Returns 2, with no buffer, when the render was
 * cancelled since the renderer was last armed. */
int onon_render_display_list(onon_renderer *renderer, fz_display_list *list, float scale, onon_irect clip, int aa_level, unsigned char *reuse, size_t reuse_cap, unsigned char **samples, size_t *out_cap, int *width, int *height, int *stride, int *x, int *y, char **err) {
	fz_context *ctx = renderer->ctx;
	fz_pixmap *pix = NULL;
	fz_device *dev = NULL;
	fz_matrix ctm = fz_scale(scale, scale);
	int cancelled = 0;
	fz_irect clip_rect = fz_make_irect(clip.x0, clip.y0, clip.x1, clip.y1);
	fz_irect bbox = fz_empty_irect;
	*err = NULL;
	*samples = NULL;
	*out_cap = 0;
	*width = 0;
	*height = 0;
	*stride = 0;
	*x = 0;
	*y = 0;
	if (__atomic_load_n(&renderer->cookie.abort, __ATOMIC_RELAXED)) {
		onon_free(reuse);
		fz_drop_display_list(ctx, list);
		return 2;
	}
	fz_var(pix);
	fz_var(dev);
	fz_var(reuse);
	fz_try(ctx) {
		fz_set_aa_level(ctx, aa_level);
		bbox = fz_round_rect(fz_transform_rect(fz_bound_display_list(ctx, list), ctm));
		bbox = fz_intersect_irect(bbox, clip_rect);
		if (fz_is_empty_irect(bbox)) {
			bbox = fz_make_irect(clip.x0, clip.y0, clip.x0, clip.y0);
		}
		*width = bbox.x1 - bbox.x0;
		*height = bbox.y1 - bbox.y0;
		if (*width < 0 || *height < 0 || *width > INT_MAX / 4) {
			fz_throw(ctx, FZ_ERROR_LIMIT, "rendered page dimensions are invalid");
		}
		*stride = *width * 4;
		*x = bbox.x0;
		*y = bbox.y0;
		if (*width > 0 && *height > 0) {
			if (*height > INT_MAX / *stride) {
				fz_throw(ctx, FZ_ERROR_LIMIT, "rendered page buffer is too large");
			}
			size_t needed = (size_t)*stride * (size_t)*height;
			if (reuse != NULL && reuse_cap >= needed) {
				*samples = reuse;
				*out_cap = reuse_cap;
				reuse = NULL;
			} else {
				onon_free(reuse);
				reuse = NULL;
				*samples = (unsigned char *)onon_alloc(needed);
				if (*samples == NULL) {
					fz_throw(ctx, FZ_ERROR_SYSTEM, "malloc failed");
				}
				*out_cap = needed;
			}
			pix = fz_new_pixmap_with_bbox_and_data(ctx, fz_device_rgb(ctx), bbox, NULL, 1, *samples);
			fz_clear_pixmap_with_value(ctx, pix, 0xff);
			dev = fz_new_draw_device(ctx, fz_identity, pix);
			fz_run_display_list(ctx, list, dev, ctm, fz_rect_from_irect(bbox), &renderer->cookie);
			fz_close_device(ctx, dev);
			cancelled = __atomic_load_n(&renderer->cookie.abort, __ATOMIC_RELAXED);
		} else {
			onon_free(reuse);
			reuse = NULL;
		}
	} fz_always(ctx) {
		fz_drop_device(ctx, dev);
		fz_drop_pixmap(ctx, pix);
		fz_drop_display_list(ctx, list);
	} fz_catch(ctx) {
		onon_free(reuse);
		onon_free(*samples);
		*samples = NULL;
		*out_cap = 0;
		*err = onon_dup_string(fz_caught_message(ctx));
		return 0;
	}
	if (cancelled) {
		onon_free(*samples);
		*samples = NULL;
		*out_cap = 0;
		return 2;
	}
	return 1;
}

void onon_free_rendered_page(unsigned char *samples) {
	onon_free(samples);
}
