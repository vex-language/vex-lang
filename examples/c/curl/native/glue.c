// The libcurl calls Vex can't make directly: libcurl passes the write
// callback's context last and takes the callback through `...`, so these
// functions take a Vex callback, context first, and install a C one.
#include <curl/curl.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

void vex_release(void *ctx);

typedef int64_t (*glue_write_fn)(void *ctx, const uint8_t *data, int64_t len);

typedef struct {
    glue_write_fn fn;
    void *ctx;
} glue_sink;

static size_t glue_write(char *data, size_t size, size_t count, void *p) {
    glue_sink *s = p;
    return (size_t)s->fn(s->ctx, (const uint8_t *)data, (int64_t)(size * count));
}

// Runs the transfer set up on [curl], passing each piece of the body to
// [fn]. The callback is only used during the call, so it is released here.
int glue_perform(CURL *curl, glue_write_fn fn, void *ctx) {
    glue_sink sink = {fn, ctx};
    curl_easy_setopt(curl, CURLOPT_WRITEFUNCTION, glue_write);
    curl_easy_setopt(curl, CURLOPT_WRITEDATA, &sink);
    CURLcode code = curl_easy_perform(curl);
    curl_easy_setopt(curl, CURLOPT_WRITEFUNCTION, NULL);
    curl_easy_setopt(curl, CURLOPT_WRITEDATA, NULL);
    vex_release(ctx);
    return code;
}

// Returns the HTTP status of the last transfer on [curl].
int64_t glue_status(CURL *curl) {
    long status = 0;
    curl_easy_getinfo(curl, CURLINFO_RESPONSE_CODE, &status);
    return status;
}

// A download on a thread of its own, reported to a Vex `async fn`.
typedef void (*glue_done_fn)(void *ctx, int64_t code, int64_t status, const uint8_t *body, int64_t len);

typedef struct {
    char *url;
    long timeout_ms;
    glue_done_fn done;
    void *ctx;
    uint8_t *body;
    size_t len, cap;
} glue_job;

static size_t glue_collect(char *data, size_t size, size_t count, void *p) {
    glue_job *job = p;
    size_t n = size * count;
    if (job->len + n > job->cap) {
        size_t cap = job->cap ? job->cap * 2 : 4096;
        while (cap < job->len + n) cap *= 2;
        uint8_t *body = realloc(job->body, cap);
        if (!body) return 0;
        job->body = body;
        job->cap = cap;
    }
    memcpy(job->body + job->len, data, n);
    job->len += n;
    return n;
}

static void *glue_run(void *p) {
    glue_job *job = p;
    long status = 0;
    CURL *curl = curl_easy_init();
    CURLcode code = CURLE_FAILED_INIT;
    if (curl) {
        curl_easy_setopt(curl, CURLOPT_URL, job->url);
        curl_easy_setopt(curl, CURLOPT_TIMEOUT_MS, job->timeout_ms);
        curl_easy_setopt(curl, CURLOPT_NOSIGNAL, 1L);
        curl_easy_setopt(curl, CURLOPT_WRITEFUNCTION, glue_collect);
        curl_easy_setopt(curl, CURLOPT_WRITEDATA, job);
        code = curl_easy_perform(curl);
        curl_easy_getinfo(curl, CURLINFO_RESPONSE_CODE, &status);
        curl_easy_cleanup(curl);
    }
    // Vex copies the body before this returns; the call itself runs later,
    // on the event loop of the isolate that started the download.
    job->done(job->ctx, code, status, job->body, (int64_t)job->len);
    vex_release(job->ctx);
    free(job->body);
    free(job->url);
    free(job);
    return NULL;
}

// Starts downloading [url] on a new thread and returns at once; [done] is
// called once, from that thread, when the download ends.
void glue_fetch_in_background(const char *url, int64_t timeout_ms, glue_done_fn done, void *ctx) {
    glue_job *job = calloc(1, sizeof *job);
    pthread_t thread;
    if (job) job->url = strdup(url);
    if (!job || !job->url) {
        done(ctx, CURLE_OUT_OF_MEMORY, 0, NULL, 0);
        vex_release(ctx);
        free(job);
        return;
    }
    job->timeout_ms = (long)timeout_ms;
    job->done = done;
    job->ctx = ctx;
    if (pthread_create(&thread, NULL, glue_run, job) != 0) {
        done(ctx, CURLE_FAILED_INIT, 0, NULL, 0);
        vex_release(ctx);
        free(job->url);
        free(job);
        return;
    }
    pthread_detach(thread);
}
