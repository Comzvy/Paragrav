mod env_tree;
mod features;
mod jni_util;
mod process;
mod redact;
mod remote_util;
mod sha256;

use std::path::Path;

use jni_util::{jstring_to_string, string_to_jstring, JBoolean, JClass, JInt, JString, JniEnv};

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeSha256File(
    env: JniEnv,
    _class: JClass,
    path: JString,
) -> JString {
    let Some(path_str) = jstring_to_string(env, path) else {
        return std::ptr::null_mut();
    };
    match sha256::sha256_file(Path::new(&path_str)) {
        Some(hex) => string_to_jstring(env, &hex),
        None => std::ptr::null_mut(),
    }
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeKillOrphanCores(
    _env: JniEnv,
    _class: JClass,
    my_pid: JInt,
) -> JBoolean {
    if process::kill_orphan_cores(my_pid) { 1 } else { 0 }
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativePrepareEnvTree(
    env: JniEnv,
    _class: JClass,
    root_dir: JString,
    target_prefix: JString,
) -> JInt {
    let Some(root_str) = jstring_to_string(env, root_dir) else {
        return -1;
    };
    let Some(prefix_str) = jstring_to_string(env, target_prefix) else {
        return -1;
    };
    env_tree::prepare_env_tree(Path::new(&root_str), &prefix_str)
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeSafeUrl(
    env: JniEnv,
    _class: JClass,
    url: JString,
) -> JString {
    let Some(url_str) = jstring_to_string(env, url) else {
        return string_to_jstring(env, "<url>");
    };
    string_to_jstring(env, &redact::safe_url(&url_str))
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeRedactLine(
    env: JniEnv,
    _class: JClass,
    line: JString,
) -> JString {
    let Some(line_str) = jstring_to_string(env, line) else {
        return std::ptr::null_mut();
    };
    string_to_jstring(env, &redact::redact_line(&line_str))
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeLogRedact(
    env: JniEnv,
    _class: JClass,
    line: JString,
) -> JString {
    let Some(line_str) = jstring_to_string(env, line) else {
        return std::ptr::null_mut();
    };
    string_to_jstring(env, &redact::redact_log(&line_str))
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeNormalizeRemoteUrl(
    env: JniEnv,
    _class: JClass,
    raw: JString,
) -> JString {
    let Some(raw_str) = jstring_to_string(env, raw) else {
        return std::ptr::null_mut();
    };
    match remote_util::normalize_remote_url(&raw_str) {
        Some(norm) => string_to_jstring(env, &norm),
        None => std::ptr::null_mut(),
    }
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeExtractInstanceId(
    env: JniEnv,
    _class: JClass,
    raw: JString,
) -> JString {
    let Some(raw_str) = jstring_to_string(env, raw) else {
        return string_to_jstring(env, "");
    };
    string_to_jstring(env, &remote_util::extract_instance_id(&raw_str))
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeDispatch(
    env: JniEnv,
    _class: JClass,
    feature: JString,
    action: JString,
    payload_json: JString,
) -> JString {
    let f = jstring_to_string(env, feature).unwrap_or_default();
    let a = jstring_to_string(env, action).unwrap_or_default();
    let p = jstring_to_string(env, payload_json).unwrap_or_default();
    string_to_jstring(env, &features::dispatch(&f, &a, &p))
}

#[no_mangle]
pub unsafe extern "C" fn Java_com_paragrav_nativebridge_AgyNative_nativeVersion(
    env: JniEnv,
    _class: JClass,
) -> JString {
    string_to_jstring(env, env!("CARGO_PKG_VERSION"))
}
