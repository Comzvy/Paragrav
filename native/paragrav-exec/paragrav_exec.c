/*
 * libparagrav-exec.so — Async-signal-safe LD_PRELOAD shim that rewrites
 * Termux hardcoded prefix paths (/data/data/com.termux/files/usr) to the
 * active Paragrav prefix ($TERMUX__PREFIX or $PREFIX) before delegating to
 * libtermux-exec.so / libc.
 *
 * Termux prebuilt binaries (git, tar, awk, etc.) hardcode
 * SHELL_PATH=/data/data/com.termux/files/usr/bin/sh. libtermux-exec.so only
 * rewrites FHS paths (/bin/..., /usr/bin/...) to $TERMUX__PREFIX, so direct
 * execve() calls with /data/data/com.termux/files/usr/... fail with ENOENT.
 */

#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <limits.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static const char TERMUX_PREFIX[] = "/data/data/com.termux/files/usr";
#define TERMUX_PREFIX_LEN (sizeof(TERMUX_PREFIX) - 1)

typedef int (*execve_fn)(const char *, char *const[], char *const[]);
typedef int (*execv_fn)(const char *, char *const[]);
typedef int (*execvp_fn)(const char *, char *const[]);
typedef int (*execvpe_fn)(const char *, char *const[], char *const[]);

static execve_fn g_real_execve = NULL;
static execv_fn g_real_execv = NULL;
static execvp_fn g_real_execvp = NULL;
static execvpe_fn g_real_execvpe = NULL;

static int is_termux_prefix(const char *path) {
    if (path == NULL) {
        return 0;
    }
    if (strncmp(path, TERMUX_PREFIX, TERMUX_PREFIX_LEN) != 0) {
        return 0;
    }
    char next = path[TERMUX_PREFIX_LEN];
    return next == '\0' || next == '/';
}

static const char *find_env_entry(char *const envp[], const char *key) {
    if (envp == NULL) {
        return NULL;
    }
    size_t key_len = strlen(key);
    for (size_t i = 0; envp[i] != NULL; i++) {
        if (strncmp(envp[i], key, key_len) == 0) {
            return envp[i] + key_len;
        }
    }
    return NULL;
}

static int resolve_target_prefix(char *const envp[], const char **out_prefix, size_t *out_len) {
    const char *val = find_env_entry(envp, "TERMUX__PREFIX=");
    if (val == NULL || val[0] == '\0') {
        val = find_env_entry(envp, "PREFIX=");
    }
    if (val == NULL || val[0] == '\0') {
        val = getenv("TERMUX__PREFIX");
    }
    if (val == NULL || val[0] == '\0') {
        val = getenv("PREFIX");
    }
    if (val == NULL || val[0] != '/') {
        return 0;
    }
    size_t len = strlen(val);
    while (len > 1 && val[len - 1] == '/') {
        len--;
    }
    if (len == TERMUX_PREFIX_LEN && memcmp(val, TERMUX_PREFIX, TERMUX_PREFIX_LEN) == 0) {
        return 0;
    }
    *out_prefix = val;
    *out_len = len;
    return 1;
}

static const char *rewrite_path(const char *path, char *buf, size_t buf_size, char *const envp[]) {
    if (!is_termux_prefix(path)) {
        return path;
    }
    const char *target = NULL;
    size_t target_len = 0;
    if (!resolve_target_prefix(envp, &target, &target_len)) {
        return path;
    }
    const char *suffix = path + TERMUX_PREFIX_LEN;
    size_t suffix_len = strlen(suffix);
    if (target_len + suffix_len >= buf_size) {
        return path;
    }
    memcpy(buf, target, target_len);
    memcpy(buf + target_len, suffix, suffix_len + 1);
    return buf;
}

static char **maybe_rewrite_argv(
    char *const argv[],
    const char *orig_path,
    const char *rewritten,
    char *stack_argv[],
    size_t stack_cap
) {
    if (argv == NULL || argv[0] == NULL || rewritten == orig_path) {
        return (char **)argv;
    }
    if (strcmp(argv[0], orig_path) != 0) {
        return (char **)argv;
    }
    size_t argc = 0;
    while (argc < stack_cap - 1 && argv[argc] != NULL) {
        argc++;
    }
    if (argv[argc] != NULL) {
        return (char **)argv;
    }
    for (size_t i = 0; i < argc; i++) {
        stack_argv[i] = argv[i];
    }
    stack_argv[0] = (char *)rewritten;
    stack_argv[argc] = NULL;
    return stack_argv;
}

__attribute__((constructor))
static void init_real_exec(void) {
    g_real_execve = (execve_fn)dlsym(RTLD_NEXT, "execve");
    g_real_execv = (execv_fn)dlsym(RTLD_NEXT, "execv");
    g_real_execvp = (execvp_fn)dlsym(RTLD_NEXT, "execvp");
    g_real_execvpe = (execvpe_fn)dlsym(RTLD_NEXT, "execvpe");
}

int execve(const char *path, char *const argv[], char *const envp[]) {
    execve_fn fn = __atomic_load_n(&g_real_execve, __ATOMIC_ACQUIRE);
    if (fn == NULL) {
        fn = (execve_fn)dlsym(RTLD_NEXT, "execve");
        __atomic_store_n(&g_real_execve, fn, __ATOMIC_RELEASE);
    }
    if (fn == NULL || (void *)fn == (void *)execve) {
        errno = ENOSYS;
        return -1;
    }
    char path_buf[PATH_MAX];
    const char *new_path = rewrite_path(path, path_buf, sizeof(path_buf), envp);
    char *stack_argv[257];
    char **new_argv = maybe_rewrite_argv(argv, path, new_path, stack_argv, 257);
    return fn(new_path, new_argv, envp);
}

int execv(const char *path, char *const argv[]) {
    execv_fn fn = __atomic_load_n(&g_real_execv, __ATOMIC_ACQUIRE);
    if (fn == NULL) {
        fn = (execv_fn)dlsym(RTLD_NEXT, "execv");
        __atomic_store_n(&g_real_execv, fn, __ATOMIC_RELEASE);
    }
    if (fn == NULL || (void *)fn == (void *)execv) {
        errno = ENOSYS;
        return -1;
    }
    char path_buf[PATH_MAX];
    const char *new_path = rewrite_path(path, path_buf, sizeof(path_buf), NULL);
    char *stack_argv[257];
    char **new_argv = maybe_rewrite_argv(argv, path, new_path, stack_argv, 257);
    return fn(new_path, new_argv);
}

int execvp(const char *file, char *const argv[]) {
    execvp_fn fn = __atomic_load_n(&g_real_execvp, __ATOMIC_ACQUIRE);
    if (fn == NULL) {
        fn = (execvp_fn)dlsym(RTLD_NEXT, "execvp");
        __atomic_store_n(&g_real_execvp, fn, __ATOMIC_RELEASE);
    }
    if (fn == NULL || (void *)fn == (void *)execvp) {
        errno = ENOSYS;
        return -1;
    }
    char path_buf[PATH_MAX];
    const char *new_path = rewrite_path(file, path_buf, sizeof(path_buf), NULL);
    char *stack_argv[257];
    char **new_argv = maybe_rewrite_argv(argv, file, new_path, stack_argv, 257);
    return fn(new_path, new_argv);
}

int execvpe(const char *file, char *const argv[], char *const envp[]) {
    execvpe_fn fn = __atomic_load_n(&g_real_execvpe, __ATOMIC_ACQUIRE);
    if (fn == NULL) {
        fn = (execvpe_fn)dlsym(RTLD_NEXT, "execvpe");
        __atomic_store_n(&g_real_execvpe, fn, __ATOMIC_RELEASE);
    }
    if (fn == NULL || (void *)fn == (void *)execvpe) {
        errno = ENOSYS;
        return -1;
    }
    char path_buf[PATH_MAX];
    const char *new_path = rewrite_path(file, path_buf, sizeof(path_buf), envp);
    char *stack_argv[257];
    char **new_argv = maybe_rewrite_argv(argv, file, new_path, stack_argv, 257);
    return fn(new_path, new_argv, envp);
}
