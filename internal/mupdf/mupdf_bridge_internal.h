#ifndef ONON_MUPDF_BRIDGE_INTERNAL_H
#define ONON_MUPDF_BRIDGE_INTERNAL_H

#include "mupdf_bridge.h"

#include <limits.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <mupdf/fitz/util.h>
#include <mupdf/pdf.h>

void *onon_alloc(size_t size);
void onon_free(void *ptr);
const fz_alloc_context *onon_allocator(void);
void onon_release_memory(void);
char *onon_dup_string(const char *src);
char *onon_dup_string_or_throw(fz_context *ctx, const char *src);
void onon_copy_quad(onon_quad *dst, const fz_quad *src);
onon_page_entry *onon_find_cached_page(onon_doc *handle, int page_number);
onon_page_entry *onon_page_entry_for(onon_doc *handle, int page_number);
fz_display_list *onon_entry_display_list(onon_doc *handle, onon_page_entry *entry);
fz_stext_page *onon_entry_text(onon_doc *handle, onon_page_entry *entry);
void onon_clear_page_entry(fz_context *ctx, onon_page_entry *entry);
void onon_invalidate_page(onon_doc *handle, int page_number);

#endif
