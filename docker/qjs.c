/* Script-only QuickJS-NG host for yt-dlp's bundled EJS solver. */
#include "quickjs.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static char *read_script(const char *path, size_t *length)
{
    FILE *file = fopen(path, "rb");
    if (!file)
        return NULL;

    long size = -1;
    if (fseek(file, 0, SEEK_END) == 0)
        size = ftell(file);
    char *script = NULL;
    if (size >= 0 && fseek(file, 0, SEEK_SET) == 0) {
        *length = (size_t)size;
        script = malloc(*length + 1);
        if (script && fread(script, 1, *length, file) != *length) {
            free(script);
            script = NULL;
        }
        if (script)
            script[*length] = '\0';
    }
    fclose(file);
    return script;
}

static JSValue console_log(JSContext *context, JSValueConst receiver,
                           int count, JSValueConst *args)
{
    (void)receiver;
    for (int index = 0; index < count; index++) {
        size_t length;
        const char *text = JS_ToCStringLen(context, &length, args[index]);
        if (!text)
            return JS_EXCEPTION;
        if (index > 0)
            fputc(' ', stdout);
        fwrite(text, 1, length, stdout);
        JS_FreeCString(context, text);
    }
    fputc('\n', stdout);
    return JS_UNDEFINED;
}

static void report_exception(JSContext *context)
{
    JSValue value = JS_GetException(context);
    const char *message = JS_ToCString(context, value);
    fprintf(stderr, "%s\n", message ? message : "JavaScript evaluation failed");
    if (message)
        JS_FreeCString(context, message);
    JS_FreeValue(context, value);
}

static int evaluate(const char *script, size_t length)
{
    JSRuntime *runtime = JS_NewRuntime();
    if (!runtime)
        return 1;
    JS_SetMemoryLimit(runtime, 512 * 1024 * 1024);
    JS_SetMaxStackSize(runtime, 4 * 1024 * 1024);
    JSContext *context = JS_NewContext(runtime);
    if (!context) {
        JS_FreeRuntime(runtime);
        return 1;
    }

    /* No module loader or QuickJS libc helpers: scripts receive only stdout. */
    JSValue global = JS_GetGlobalObject(context);
    JSValue console = JS_NewObject(context);
    JS_SetPropertyStr(context, console, "log",
                      JS_NewCFunction(context, console_log, "log", 1));
    JS_SetPropertyStr(context, global, "console", console);
    JS_FreeValue(context, global);

    JSValue value = JS_Eval(context, script, length, "<yt-dlp EJS>", JS_EVAL_TYPE_GLOBAL);
    int status = 0;
    if (JS_IsException(value)) {
        report_exception(context);
        status = 1;
    } else {
        JSContext *job_context = NULL;
        int pending;
        while ((pending = JS_ExecutePendingJob(runtime, &job_context)) > 0)
            ;
        if (pending < 0) {
            report_exception(job_context ? job_context : context);
            status = 1;
        }
    }
    JS_FreeValue(context, value);
    JS_FreeContext(context);
    JS_FreeRuntime(runtime);
    return status || fflush(stdout) == EOF || ferror(stdout);
}

int main(int count, char **args)
{
    if (count == 2 && (!strcmp(args[1], "--help") || !strcmp(args[1], "--version"))) {
        printf("QuickJS-ng version %s\nusage: qjs --script file\n", JS_GetVersion());
        return 0;
    }
    if (count != 3 || strcmp(args[1], "--script")) {
        fputs("usage: qjs --script file\n", stderr);
        return 2;
    }
    size_t length;
    char *script = read_script(args[2], &length);
    if (!script) {
        fputs("could not read the JavaScript input file\n", stderr);
        return 1;
    }
    int status = evaluate(script, length);
    free(script);
    return status;
}
