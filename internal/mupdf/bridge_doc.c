#include "mupdf_bridge_internal.h"

/* MuPDF requires lock callbacks before contexts can be cloned. The locks are
 * shared by every context; onon_init_locks runs before first use. */
#if defined(_WIN32)
#include <windows.h>
typedef SRWLOCK onon_mutex; /* zeroed == SRWLOCK_INIT */
#define onon_mutex_try(m) TryAcquireSRWLockExclusive(m)
#define onon_mutex_lock(m) AcquireSRWLockExclusive(m)
#define onon_mutex_unlock(m) ReleaseSRWLockExclusive(m)
#elif defined(__APPLE__)
#include <os/lock.h>
typedef os_unfair_lock onon_mutex; /* zeroed == OS_UNFAIR_LOCK_INIT */
#define onon_mutex_try(m) os_unfair_lock_trylock(m)
#define onon_mutex_lock(m) os_unfair_lock_lock(m)
#define onon_mutex_unlock(m) os_unfair_lock_unlock(m)
#else
#include <pthread.h>
typedef pthread_mutex_t onon_mutex;
#define onon_mutex_try(m) (pthread_mutex_trylock(m) == 0)
#define onon_mutex_lock(m) pthread_mutex_lock(m)
#define onon_mutex_unlock(m) pthread_mutex_unlock(m)
#endif

static onon_mutex onon_mutexes[FZ_LOCK_MAX];

#if defined(_WIN32) || defined(__APPLE__)
static void onon_init_locks(void) {}
#else
static pthread_once_t onon_locks_once = PTHREAD_ONCE_INIT;

static void onon_init_mutexes(void) {
	for (int i = 0; i < FZ_LOCK_MAX; i++) {
		pthread_mutex_init(&onon_mutexes[i], NULL);
	}
}

static void onon_init_locks(void) {
	pthread_once(&onon_locks_once, onon_init_mutexes);
}
#endif

static void onon_pause(void) {
#if defined(__aarch64__)
	__asm__ volatile("isb");
#elif defined(__x86_64__) || defined(__i386__)
	__asm__ volatile("pause");
#endif
}

/* Drawing takes a lock several times for each glyph and holds it for tens of
 * nanoseconds, so a thread that finds it held tries again for a moment before
 * it sleeps: with four threads drawing text, sleeping costs twice the time. */
static void onon_lock(void *user, int lock) {
	(void)user;
	for (int tries = 0; tries < 40; tries++) {
		if (onon_mutex_try(&onon_mutexes[lock])) {
			return;
		}
		for (int i = 0; i < 8; i++) {
			onon_pause();
		}
	}
	onon_mutex_lock(&onon_mutexes[lock]);
}

static void onon_unlock(void *user, int lock) {
	(void)user;
	onon_mutex_unlock(&onon_mutexes[lock]);
}

static fz_locks_context onon_locks = { NULL, onon_lock, onon_unlock };

char *onon_dup_string(const char *src) {
	if (src == NULL) {
		return NULL;
	}
	size_t n = strlen(src) + 1;
	char *dst = (char *)malloc(n);
	if (dst != NULL) {
		memcpy(dst, src, n);
	}
	return dst;
}

char *onon_dup_string_or_throw(fz_context *ctx, const char *src) {
	char *dst = onon_dup_string(src);
	if (src != NULL && dst == NULL) {
		fz_throw(ctx, FZ_ERROR_SYSTEM, "malloc failed");
	}
	return dst;
}

static void onon_silent_callback(void *user, const char *message) {
	(void)user;
	(void)message;
}

static char *onon_missing_handler_error(const char *path) {
	const char *prefix = "cannot find document handler for file: ";
	size_t n = strlen(prefix) + strlen(path) + 1;
	char *dst = (char *)malloc(n);
	if (dst != NULL) {
		snprintf(dst, n, "%s%s", prefix, path);
	}
	return dst;
}

void onon_copy_quad(onon_quad *dst, const fz_quad *src) {
	dst->ul.x = src->ul.x;
	dst->ul.y = src->ul.y;
	dst->ur.x = src->ur.x;
	dst->ur.y = src->ur.y;
	dst->ll.x = src->ll.x;
	dst->ll.y = src->ll.y;
	dst->lr.x = src->lr.x;
	dst->lr.y = src->lr.y;
}

void onon_clear_page_entry(fz_context *ctx, onon_page_entry *entry) {
	fz_drop_stext_page(ctx, entry->text);
	entry->text = NULL;
	fz_drop_display_list(ctx, entry->list);
	entry->list = NULL;
	fz_drop_page(ctx, entry->page);
	entry->page = NULL;
	entry->number = -1;
	entry->used = 0;
}

onon_page_entry *onon_find_cached_page(onon_doc *handle, int page_number) {
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		onon_page_entry *entry = &handle->pages[i];
		if (entry->number == page_number) {
			return entry;
		}
	}
	return NULL;
}

/* Returns the cache entry for a page, loading it into the least recently
 * used slot when needed. Throws when the page cannot be loaded. */
onon_page_entry *onon_page_entry_for(onon_doc *handle, int page_number) {
	onon_page_entry *victim = &handle->pages[0];
	fz_page *page;
	if (page_number < 0 || page_number >= handle->page_count) {
		fz_throw(handle->ctx, FZ_ERROR_ARGUMENT, "page number out of range");
	}
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		onon_page_entry *entry = &handle->pages[i];
		if (entry->number == page_number) {
			entry->used = ++handle->clock;
			return entry;
		}
		if (entry->used < victim->used) {
			victim = entry;
		}
	}
	page = fz_load_page(handle->ctx, handle->doc, page_number);
	onon_clear_page_entry(handle->ctx, victim);
	victim->number = page_number;
	victim->page = page;
	victim->used = ++handle->clock;
	return victim;
}

onon_doc *onon_open_document(const char *path, const char *password, size_t store_size, char **err) {
	onon_doc *handle = NULL;
	fz_context *ctx = NULL;
	fz_document *doc = NULL;
	const fz_document_handler *handler = NULL;
	int needs_password = 0;
	int authenticated = 1;
	*err = NULL;
	onon_init_locks();
	ctx = fz_new_context(onon_allocator(), &onon_locks, store_size);
	if (ctx == NULL) {
		*err = onon_dup_string("fz_new_context failed");
		return NULL;
	}
	fz_set_warning_callback(ctx, onon_silent_callback, NULL);
	fz_set_error_callback(ctx, onon_silent_callback, NULL);
	fz_try(ctx) {
		fz_register_document_handlers(ctx);
		handler = fz_recognize_document_content(ctx, path);
		if (handler != NULL) {
			doc = fz_open_document(ctx, path);
			needs_password = fz_needs_password(ctx, doc);
			if (needs_password != 0) {
				authenticated = password != NULL && fz_authenticate_password(ctx, doc, password) != 0;
			}
		}
	} fz_catch(ctx) {
		*err = onon_dup_string(fz_caught_message(ctx));
	}
	if (*err == NULL && handler == NULL) {
		*err = onon_missing_handler_error(path);
	}
	if (*err == NULL && needs_password != 0 && authenticated == 0) {
		*err = onon_dup_string("invalid or missing document password");
	}
	if (*err != NULL) {
		if (doc != NULL) {
			fz_drop_document(ctx, doc);
		}
		fz_drop_context(ctx);
		return NULL;
	}
	handle = (onon_doc *)malloc(sizeof(onon_doc));
	if (handle == NULL) {
		fz_drop_document(ctx, doc);
		fz_drop_context(ctx);
		*err = onon_dup_string("malloc failed");
		return NULL;
	}
	fz_try(ctx) {
		pdf_document *pdf = pdf_specifics(ctx, doc);
		if (pdf != NULL) {
			pdf_enable_journal(ctx, pdf);
		}
	} fz_catch(ctx) {
		/* Editing still works without undo. */
	}
	memset(handle, 0, sizeof(*handle));
	handle->ctx = ctx;
	handle->doc = doc;
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		handle->pages[i].number = -1;
	}
	return handle;
}

void onon_close_document(onon_doc *handle) {
	if (handle == NULL) {
		return;
	}
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		onon_clear_page_entry(handle->ctx, &handle->pages[i]);
	}
	fz_drop_document(handle->ctx, handle->doc);
	if (handle->ctx != NULL) {
		fz_drop_context(handle->ctx);
	}
	free(handle);
	onon_release_memory();
}

void onon_shrink_caches(onon_doc *handle) {
	if (handle == NULL || handle->ctx == NULL) {
		return;
	}
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		onon_clear_page_entry(handle->ctx, &handle->pages[i]);
	}
	fz_empty_store(handle->ctx);
	onon_release_memory();
}

void onon_trim_store(onon_doc *handle, unsigned int percent) {
	fz_shrink_store(handle->ctx, percent);
	onon_release_memory();
}

int onon_count_pages(onon_doc *handle, int *count, char **err) {
	*err = NULL;
	*count = 0;
	fz_try(handle->ctx) {
		*count = fz_count_pages(handle->ctx, handle->doc);
		handle->page_count = *count;
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Page metrics are read for every page up front, so the page is loaded
 * transiently instead of filling the page cache. */
/* A page's bounds and label. PDF pages are read from the page tree, which
 * is much cheaper than loading the page with its annotations. */
int onon_page_info(onon_doc *handle, int page_number, onon_rect *bounds, char **label, char **err) {
	pdf_document *pdf = pdf_specifics(handle->ctx, handle->doc);
	fz_page *page = NULL;
	fz_rect rect = fz_empty_rect;
	fz_matrix ctm;
	char buf[64] = { 0 };
	*label = NULL;
	*err = NULL;
	fz_var(page);
	fz_try(handle->ctx) {
		if (pdf) {
			pdf_page_obj_transform(handle->ctx, pdf_lookup_page_obj(handle->ctx, pdf, page_number), &rect, &ctm);
			rect = fz_transform_rect(rect, ctm);
			pdf_page_label(handle->ctx, pdf, page_number, buf, sizeof(buf));
		} else {
			page = fz_load_page(handle->ctx, handle->doc, page_number);
			rect = fz_bound_page(handle->ctx, page);
			fz_page_label(handle->ctx, page, buf, sizeof(buf));
		}
	} fz_always(handle->ctx) {
		fz_drop_page(handle->ctx, page);
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	bounds->x0 = rect.x0;
	bounds->y0 = rect.y0;
	bounds->x1 = rect.x1;
	bounds->y1 = rect.y1;
	if (buf[0] != '\0') {
		*label = onon_dup_string(buf);
		if (*label == NULL) {
			*err = onon_dup_string("malloc failed");
			return 0;
		}
	}
	return 1;
}

/* Bounds of everything a page draws, from a transient load like
 * onon_page_info. */
int onon_page_content_bounds(onon_doc *handle, int page_number, onon_rect *out, char **err) {
	fz_page *page = NULL;
	fz_device *dev = NULL;
	fz_rect rect = fz_empty_rect;
	onon_page_entry *cached = onon_find_cached_page(handle, page_number);
	*err = NULL;
	fz_var(page);
	fz_var(dev);
	fz_try(handle->ctx) {
		dev = fz_new_bbox_device(handle->ctx, &rect);
		if (cached != NULL && cached->list != NULL) {
			fz_run_display_list(handle->ctx, cached->list, dev, fz_identity, fz_infinite_rect, NULL);
			pdf_page *pdf = handle->hide_notes ? pdf_page_from_fz_page(handle->ctx, cached->page) : NULL;
			for (pdf_annot *a = pdf ? pdf_first_annot(handle->ctx, pdf) : NULL; a != NULL; a = pdf_next_annot(handle->ctx, a)) {
				if (pdf_annot_type(handle->ctx, a) == PDF_ANNOT_TEXT) {
					pdf_run_annot(handle->ctx, a, dev, fz_identity, NULL);
				}
			}
		} else {
			page = fz_load_page(handle->ctx, handle->doc, page_number);
			fz_run_page(handle->ctx, page, dev, fz_identity, NULL);
		}
		fz_close_device(handle->ctx, dev);
	} fz_always(handle->ctx) {
		fz_drop_device(handle->ctx, dev);
		fz_drop_page(handle->ctx, page);
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	if (fz_is_empty_rect(rect)) {
		rect = fz_make_rect(0, 0, 0, 0);
	}
	out->x0 = rect.x0;
	out->y0 = rect.y0;
	out->x1 = rect.x1;
	out->y1 = rect.y1;
	return 1;
}

int onon_lookup_metadata(onon_doc *handle, const char *key, char **out, char **err) {
	int size = 0;
	*out = NULL;
	*err = NULL;
	fz_try(handle->ctx) {
		size = fz_lookup_metadata(handle->ctx, handle->doc, key, NULL, 0);
		if (size > 0) {
			*out = (char *)malloc((size_t)size);
			if (*out == NULL) {
				fz_throw(handle->ctx, FZ_ERROR_SYSTEM, "malloc failed");
			}
			fz_lookup_metadata(handle->ctx, handle->doc, key, *out, (size_t)size);
		}
	} fz_catch(handle->ctx) {
		free(*out);
		*out = NULL;
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_string(char *value) {
	free(value);
}

/* Draws a page as fz_run_page does, but for the icons of its notes. */
static void onon_run_page_without_notes(fz_context *ctx, pdf_page *page, fz_device *dev) {
	pdf_run_page_contents(ctx, page, dev, fz_identity, NULL);
	for (pdf_annot *a = pdf_first_annot(ctx, page); a != NULL; a = pdf_next_annot(ctx, a)) {
		if (pdf_annot_type(ctx, a) != PDF_ANNOT_TEXT) {
			pdf_run_annot(ctx, a, dev, fz_identity, NULL);
		}
	}
	pdf_run_page_widgets(ctx, page, dev, fz_identity, NULL);
}

fz_display_list *onon_entry_display_list(onon_doc *handle, onon_page_entry *entry) {
	fz_context *ctx = handle->ctx;
	pdf_page *page = handle->hide_notes ? pdf_page_from_fz_page(ctx, entry->page) : NULL;
	fz_display_list *list = NULL;
	fz_device *dev = NULL;
	if (entry->list == NULL && page == NULL) {
		entry->list = fz_new_display_list_from_page(ctx, entry->page);
	}
	if (entry->list != NULL) {
		return entry->list;
	}
	fz_var(list);
	fz_var(dev);
	fz_try(ctx) {
		list = fz_new_display_list(ctx, fz_bound_page(ctx, entry->page));
		dev = fz_new_list_device(ctx, list);
		onon_run_page_without_notes(ctx, page, dev);
		fz_close_device(ctx, dev);
	} fz_always(ctx) {
		fz_drop_device(ctx, dev);
	} fz_catch(ctx) {
		fz_drop_display_list(ctx, list);
		fz_rethrow(ctx);
	}
	return entry->list = list;
}

/* The cached text keeps image blocks so their bounds are known; text
 * lookups skip them by block type. */
fz_stext_page *onon_entry_text(onon_doc *handle, onon_page_entry *entry) {
	fz_context *ctx = handle->ctx;
	if (entry->text == NULL) {
		fz_stext_options opts;
		memset(&opts, 0, sizeof(opts));
		opts.flags = FZ_STEXT_PRESERVE_IMAGES;
		entry->text = fz_new_stext_page_from_display_list(ctx, onon_entry_display_list(handle, entry), &opts);
	}
	return entry->text;
}

int onon_page_image_bounds(onon_doc *handle, int page_number, onon_rect **out, int *count, char **err) {
	*out = NULL;
	*count = 0;
	*err = NULL;
	fz_try(handle->ctx) {
		fz_stext_page *text = onon_entry_text(handle, onon_page_entry_for(handle, page_number));
		int n = 0;
		for (fz_stext_block *block = text->first_block; block != NULL; block = block->next) {
			n += block->type == FZ_STEXT_BLOCK_IMAGE;
		}
		if (n > 0) {
			*out = (onon_rect *)calloc((size_t)n, sizeof(onon_rect));
			if (*out == NULL) {
				fz_throw(handle->ctx, FZ_ERROR_SYSTEM, "calloc failed");
			}
			for (fz_stext_block *block = text->first_block; block != NULL; block = block->next) {
				if (block->type == FZ_STEXT_BLOCK_IMAGE) {
					onon_rect *r = &(*out)[(*count)++];
					r->x0 = block->bbox.x0;
					r->y0 = block->bbox.y0;
					r->x1 = block->bbox.x1;
					r->y1 = block->bbox.y1;
				}
			}
		}
	} fz_catch(handle->ctx) {
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

/* Drops what was derived from a page so an edit shows on the next use. */
void onon_invalidate_page(onon_doc *handle, int page_number) {
	for (int i = 0; i < ONON_PAGE_CACHE_SIZE; i++) {
		onon_page_entry *entry = &handle->pages[i];
		if (entry->number == page_number) {
			fz_drop_stext_page(handle->ctx, entry->text);
			entry->text = NULL;
			fz_drop_display_list(handle->ctx, entry->list);
			entry->list = NULL;
		}
	}
}


int onon_load_links(onon_doc *handle, int page_number, onon_link_result *out, char **err) {
	fz_page *page = NULL;
	fz_link *links = NULL;
	onon_link *items = NULL;
	int count = 0;
	*err = NULL;
	out->links = NULL;
	out->link_count = 0;
	fz_var(links);
	fz_var(items);
	fz_try(handle->ctx) {
		page = onon_page_entry_for(handle, page_number)->page;
		links = fz_load_links(handle->ctx, page);
		for (fz_link *link = links; link != NULL; link = link->next) {
			count++;
		}
		if (count > 0) {
			items = (onon_link *)calloc(count, sizeof(onon_link));
			if (items == NULL) {
				fz_throw(handle->ctx, FZ_ERROR_SYSTEM, "calloc failed");
			}
			int i = 0;
			for (fz_link *link = links; link != NULL; link = link->next, i++) {
				float xp = NAN;
				float yp = NAN;
				items[i].rect.x0 = link->rect.x0;
				items[i].rect.y0 = link->rect.y0;
				items[i].rect.x1 = link->rect.x1;
				items[i].rect.y1 = link->rect.y1;
				items[i].uri = onon_dup_string_or_throw(handle->ctx, link->uri);
				items[i].is_external = link->uri ? fz_is_external_link(handle->ctx, link->uri) : 0;
				items[i].page_number = -1;
				if (link->uri != NULL && !items[i].is_external) {
					fz_location loc = fz_resolve_link(handle->ctx, handle->doc, link->uri, &xp, &yp);
					items[i].page_number = fz_page_number_from_location(handle->ctx, handle->doc, loc);
					if (!isnan(xp)) {
						items[i].x = xp;
						items[i].has_x = 1;
					}
					if (!isnan(yp)) {
						items[i].y = yp;
						items[i].has_y = 1;
					}
				}
			}
		}
		out->links = items;
		out->link_count = count;
		items = NULL;
	} fz_always(handle->ctx) {
		if (links != NULL) {
			fz_drop_link(handle->ctx, links);
		}
	} fz_catch(handle->ctx) {
		if (items != NULL) {
			for (int i = 0; i < count; i++) {
				free(items[i].uri);
			}
			free(items);
		}
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_link_result(onon_link_result *result) {
	if (result == NULL) {
		return;
	}
	for (int i = 0; i < result->link_count; i++) {
		free(result->links[i].uri);
	}
	free(result->links);
	result->links = NULL;
	result->link_count = 0;
}

static int onon_count_outline_items(fz_outline *outline) {
	int count = 0;
	for (fz_outline *node = outline; node != NULL; node = node->next) {
		count++;
		if (node->down != NULL) {
			count += onon_count_outline_items(node->down);
		}
	}
	return count;
}

static void onon_fill_outline_items(onon_doc *handle, fz_outline *outline, int depth, int parent, onon_outline_item *items, int *index) {
	for (fz_outline *node = outline; node != NULL; node = node->next) {
		int current = *index;
		items[current].title = onon_dup_string_or_throw(handle->ctx, node->title ? node->title : "");
		items[current].uri = onon_dup_string_or_throw(handle->ctx, node->uri);
		items[current].is_external = node->uri ? fz_is_external_link(handle->ctx, node->uri) : 0;
		items[current].page_number = -1;
		items[current].depth = depth;
		items[current].parent = parent;
		items[current].has_children = node->down != NULL;
		if (node->uri != NULL && !items[current].is_external) {
			float xp = NAN;
			float yp = NAN;
			fz_location loc = fz_resolve_link(handle->ctx, handle->doc, node->uri, &xp, &yp);
			items[current].page_number = fz_page_number_from_location(handle->ctx, handle->doc, loc);
			if (!isnan(xp)) {
				items[current].x = xp;
				items[current].has_x = 1;
			}
			if (!isnan(yp)) {
				items[current].y = yp;
				items[current].has_y = 1;
			}
		} else if (node->page.page >= 0) {
			items[current].page_number = fz_page_number_from_location(handle->ctx, handle->doc, node->page);
		}
		(*index)++;
		if (node->down != NULL) {
			onon_fill_outline_items(handle, node->down, depth + 1, current, items, index);
		}
	}
}

int onon_load_outline(onon_doc *handle, onon_outline_result *out, char **err) {
	fz_outline *outline = NULL;
	onon_outline_item *items = NULL;
	int count = 0;
	int index = 0;
	*err = NULL;
	out->items = NULL;
	out->item_count = 0;
	fz_var(outline);
	fz_var(items);
	fz_try(handle->ctx) {
		outline = fz_load_outline(handle->ctx, handle->doc);
		count = onon_count_outline_items(outline);
		if (count > 0) {
			items = (onon_outline_item *)calloc(count, sizeof(onon_outline_item));
			if (items == NULL) {
				fz_throw(handle->ctx, FZ_ERROR_SYSTEM, "calloc failed");
			}
			onon_fill_outline_items(handle, outline, 0, -1, items, &index);
		}
		out->items = items;
		out->item_count = count;
		items = NULL;
	} fz_always(handle->ctx) {
		if (outline != NULL) {
			fz_drop_outline(handle->ctx, outline);
		}
	} fz_catch(handle->ctx) {
		if (items != NULL) {
			for (int i = 0; i < count; i++) {
				free(items[i].title);
				free(items[i].uri);
			}
			free(items);
		}
		*err = onon_dup_string(fz_caught_message(handle->ctx));
		return 0;
	}
	return 1;
}

void onon_free_outline_result(onon_outline_result *result) {
	if (result == NULL) {
		return;
	}
	for (int i = 0; i < result->item_count; i++) {
		free(result->items[i].title);
		free(result->items[i].uri);
	}
	free(result->items);
	result->items = NULL;
	result->item_count = 0;
}


/* A single probe context is enough: callers serialise access, and this is only
 * used to ask MuPDF which names its compiled-in handlers recognise. */
static fz_context *onon_probe_ctx = NULL;

int onon_recognize_document_name(const char *name) {
	const fz_document_handler *handler = NULL;
	if (onon_probe_ctx == NULL) {
		onon_probe_ctx = fz_new_context(NULL, NULL, FZ_STORE_DEFAULT);
		if (onon_probe_ctx == NULL) {
			return 0;
		}
		fz_set_warning_callback(onon_probe_ctx, onon_silent_callback, NULL);
		fz_set_error_callback(onon_probe_ctx, onon_silent_callback, NULL);
		fz_try(onon_probe_ctx) {
			fz_register_document_handlers(onon_probe_ctx);
		} fz_catch(onon_probe_ctx) {
			fz_drop_context(onon_probe_ctx);
			onon_probe_ctx = NULL;
			return 0;
		}
	}
	fz_try(onon_probe_ctx) {
		handler = fz_recognize_document(onon_probe_ctx, name);
	} fz_catch(onon_probe_ctx) {
		return 0;
	}
	return handler != NULL ? 1 : 0;
}
