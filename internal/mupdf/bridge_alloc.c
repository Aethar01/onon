#include "mupdf_bridge_internal.h"

/* Emptying a document's caches should give its memory back to the system, but
 * malloc keeps the large blocks, mostly decoded images, that MuPDF frees.
 *
 * On macOS nothing makes malloc let go of them, so blocks of
 * ONON_MAP_THRESHOLD bytes or more are mapped instead, and unmapped when they
 * are freed. glibc lets go when asked, which spares Linux the page faults of
 * mapping each block anew, and the Windows heap maps large blocks itself. */
#ifndef __APPLE__

#ifdef __GLIBC__
#include <malloc.h>
#endif

void *onon_alloc(size_t size) { return malloc(size); }
void onon_free(void *ptr) { free(ptr); }
const fz_alloc_context *onon_allocator(void) { return NULL; }

void onon_release_memory(void) {
#ifdef __GLIBC__
	malloc_trim(0);
#endif
}

#else
#include <malloc/malloc.h>
#include <pthread.h>
#include <sys/mman.h>
#include <unistd.h>

enum { ONON_MAP_THRESHOLD = 256 << 10, ONON_MAP_BUCKETS = 1024 };

/* The size of each mapped block, by address. Only a block on a page boundary
 * can be mapped, so few of malloc's are ever looked up here. */
typedef struct onon_mapping {
	void *ptr;
	size_t size;
	struct onon_mapping *next;
} onon_mapping;

static onon_mapping *onon_mappings[ONON_MAP_BUCKETS];
static pthread_mutex_t onon_mappings_mutex = PTHREAD_MUTEX_INITIALIZER;
static pthread_once_t onon_page_size_once = PTHREAD_ONCE_INIT;
static size_t onon_page_size;

static void onon_init_page_size(void) {
	onon_page_size = (size_t)sysconf(_SC_PAGESIZE);
}

static onon_mapping **onon_bucket(const void *ptr) {
	return &onon_mappings[((uintptr_t)ptr / onon_page_size) % ONON_MAP_BUCKETS];
}

void *onon_alloc(size_t size) {
	onon_mapping *mapping;
	if (size < ONON_MAP_THRESHOLD) {
		return malloc(size);
	}
	pthread_once(&onon_page_size_once, onon_init_page_size);
	mapping = (onon_mapping *)malloc(sizeof(*mapping));
	if (mapping == NULL) {
		return NULL;
	}
	mapping->size = size;
	mapping->ptr = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
	if (mapping->ptr == MAP_FAILED) {
		free(mapping);
		return NULL;
	}
	pthread_mutex_lock(&onon_mappings_mutex);
	mapping->next = *onon_bucket(mapping->ptr);
	*onon_bucket(mapping->ptr) = mapping;
	pthread_mutex_unlock(&onon_mappings_mutex);
	return mapping->ptr;
}

/* Returns the size of the mapped block at ptr, or 0 if malloc gave it. The
 * block is forgotten when forget is set. */
static size_t onon_mapped_size(void *ptr, int forget) {
	size_t size = 0;
	pthread_once(&onon_page_size_once, onon_init_page_size);
	if ((uintptr_t)ptr % onon_page_size != 0) {
		return 0;
	}
	pthread_mutex_lock(&onon_mappings_mutex);
	for (onon_mapping **at = onon_bucket(ptr); *at != NULL; at = &(*at)->next) {
		onon_mapping *mapping = *at;
		if (mapping->ptr == ptr) {
			size = mapping->size;
			if (forget) {
				*at = mapping->next;
				free(mapping);
			}
			break;
		}
	}
	pthread_mutex_unlock(&onon_mappings_mutex);
	return size;
}

void onon_free(void *ptr) {
	size_t size;
	if (ptr == NULL) {
		return;
	}
	size = onon_mapped_size(ptr, 1);
	if (size > 0) {
		munmap(ptr, size);
	} else {
		free(ptr);
	}
}

static void *onon_fz_malloc(void *user, size_t size) {
	(void)user;
	return onon_alloc(size);
}

static void onon_fz_free(void *user, void *ptr) {
	(void)user;
	onon_free(ptr);
}

static void *onon_fz_realloc(void *user, void *ptr, size_t size) {
	void *grown;
	size_t old;
	(void)user;
	if (ptr == NULL) {
		return onon_alloc(size);
	}
	old = onon_mapped_size(ptr, 0);
	if (old == 0) {
		if (size < ONON_MAP_THRESHOLD) {
			return realloc(ptr, size);
		}
		old = malloc_size(ptr);
	}
	grown = onon_alloc(size);
	if (grown != NULL) {
		memcpy(grown, ptr, old < size ? old : size);
		onon_free(ptr);
	}
	return grown;
}

static const fz_alloc_context onon_alloc_context = { NULL, onon_fz_malloc, onon_fz_realloc, onon_fz_free };

const fz_alloc_context *onon_allocator(void) {
	return &onon_alloc_context;
}

void onon_release_memory(void) {}

#endif
