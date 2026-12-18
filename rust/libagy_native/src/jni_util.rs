use std::os::raw::c_void;

// Minimal JNI ABI definitions (ARM64 LP64).
pub type JniEnv = *mut *const JniNativeInterface;
pub type JClass = *mut c_void;
pub type JString = *mut c_void;
pub type JChar = u16;
pub type JInt = i32;
pub type JSize = JInt;
pub type JBoolean = u8;

const STACK_UTF16_CAP: usize = 256;

#[repr(C)]
pub struct JniNativeInterface {
    reserved0: *const c_void,
    reserved1: *const c_void,
    reserved2: *const c_void,
    reserved3: *const c_void,
    _pad1: [*const c_void; 159],
    // Index 163: NewString (UTF-16)
    new_string: unsafe extern "C" fn(env: JniEnv, unicode_chars: *const JChar, len: JSize) -> JString,
    // Index 164: GetStringLength (UTF-16 code unit count)
    get_string_length: unsafe extern "C" fn(env: JniEnv, str: JString) -> JSize,
    // Index 165: GetStringChars (UTF-16)
    get_string_chars:
        unsafe extern "C" fn(env: JniEnv, str: JString, is_copy: *mut JBoolean) -> *const JChar,
    // Index 166: ReleaseStringChars (UTF-16)
    release_string_chars:
        unsafe extern "C" fn(env: JniEnv, str: JString, chars: *const JChar),
    _pad2: [*const c_void; 61],
    // Index 228: ExceptionCheck (returns JNI_TRUE (1) if a JVM exception is pending)
    exception_check: unsafe extern "C" fn(env: JniEnv) -> JBoolean,
}

struct StringCharsGuard {
    env: JniEnv,
    jstr: JString,
    ptr: *const JChar,
    release: unsafe extern "C" fn(env: JniEnv, str: JString, chars: *const JChar),
}

impl Drop for StringCharsGuard {
    fn drop(&mut self) {
        unsafe {
            (self.release)(self.env, self.jstr, self.ptr);
        }
    }
}

/// Returns `true` if `env` is valid and has a pending JVM exception.
///
/// # Safety
/// `env` must be either null or a valid JNI environment pointer for the current thread.
#[inline]
pub unsafe fn has_pending_exception(env: JniEnv) -> bool {
    if env.is_null() || (*env).is_null() {
        return false;
    }
    ((**env).exception_check)(env) != 0
}

/// Converts a JNI `jstring` (UTF-16) to a Rust `String`, returning `None` on null inputs,
/// pending JVM exceptions, or allocation/JNI failure.
///
/// # Safety
/// `env` must be either null or a valid JNI environment pointer for the current thread,
/// and `s` must be either null or a valid local/global JNI `jstring` reference.
pub unsafe fn jstring_to_string(env: JniEnv, s: JString) -> Option<String> {
    if env.is_null() || (*env).is_null() || s.is_null() {
        return None;
    }
    let vtable = &**env;
    if has_pending_exception(env) {
        return None;
    }
    let len = (vtable.get_string_length)(env, s);
    if len < 0 || has_pending_exception(env) {
        return None;
    }
    if len == 0 {
        return Some(String::new());
    }
    let unit_len = len as usize;
    if unit_len
        .checked_mul(std::mem::size_of::<JChar>())
        .is_none_or(|bytes| bytes > isize::MAX as usize)
    {
        return None;
    }
    let ptr = (vtable.get_string_chars)(env, s, std::ptr::null_mut());
    if ptr.is_null() {
        return None;
    }
    let _guard = StringCharsGuard {
        env,
        jstr: s,
        ptr,
        release: vtable.release_string_chars,
    };
    if (ptr as usize).is_multiple_of(std::mem::align_of::<JChar>()) {
        let slice = std::slice::from_raw_parts(ptr, unit_len);
        Some(String::from_utf16_lossy(slice))
    } else {
        let mut units = Vec::with_capacity(unit_len);
        for i in 0..unit_len {
            units.push(std::ptr::read_unaligned(ptr.add(i)));
        }
        Some(String::from_utf16_lossy(&units))
    }
}

/// Converts a Rust `&str` to a newly allocated JNI `jstring` (UTF-16), returning null
/// on invalid `env`, pending JVM exceptions, or size overflow.
///
/// # Safety
/// `env` must be either null or a valid JNI environment pointer for the current thread.
pub unsafe fn string_to_jstring(env: JniEnv, s: &str) -> JString {
    if env.is_null() || (*env).is_null() {
        return std::ptr::null_mut();
    }
    let vtable = &**env;
    if has_pending_exception(env) {
        return std::ptr::null_mut();
    }
    let new_string = vtable.new_string;
    if s.is_empty() {
        let empty_sentinel: JChar = 0;
        return new_string(env, &empty_sentinel as *const JChar, 0);
    }

    // Fast path: stack-allocated UTF-16 buffer avoids a heap allocation on typical
    // short JNI return values (SHA-256 hex, URLs, instance IDs, versions, short log lines).
    // Mathematically, UTF-16 code unit count is always <= UTF-8 byte length.
    if s.len() <= STACK_UTF16_CAP {
        let mut stack_buf = [0u16; STACK_UTF16_CAP];
        let mut idx = 0usize;
        for unit in s.encode_utf16() {
            if let Some(slot) = stack_buf.get_mut(idx) {
                *slot = unit;
                idx += 1;
            } else {
                break;
            }
        }
        return new_string(env, stack_buf.as_ptr(), idx as JSize);
    }

    let utf16: Vec<JChar> = s.encode_utf16().collect();
    let Ok(len) = JSize::try_from(utf16.len()) else {
        return std::ptr::null_mut();
    };
    new_string(env, utf16.as_ptr(), len)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::RefCell;

    #[repr(C)]
    struct MockJniEnv {
        functions: *const JniNativeInterface,
        strings: RefCell<Vec<Box<[JChar]>>>,
        active_pins: RefCell<usize>,
        force_null_chars: bool,
        force_neg_len: bool,
        pending_exception: bool,
    }

    struct MockJString {
        units: Box<[JChar]>,
    }

    unsafe extern "C" fn mock_new_string(
        env: JniEnv,
        unicode_chars: *const JChar,
        len: JSize,
    ) -> JString {
        assert!(!unicode_chars.is_null(), "NewString received null pointer");
        assert!(len >= 0, "NewString received negative length");
        let slice = if len == 0 {
            &[]
        } else {
            std::slice::from_raw_parts(unicode_chars, len as usize)
        };
        let boxed = Box::new(MockJString {
            units: slice.to_vec().into_boxed_slice(),
        });
        let mock = &*(env as *const MockJniEnv);
        mock.strings.borrow_mut().push(boxed.units.clone());
        Box::into_raw(boxed) as JString
    }

    unsafe extern "C" fn mock_get_string_length(env: JniEnv, s: JString) -> JSize {
        let mock = &*(env as *const MockJniEnv);
        if mock.force_neg_len {
            return -1;
        }
        let js = &*(s as *const MockJString);
        js.units.len() as JSize
    }

    unsafe extern "C" fn mock_get_string_chars(
        env: JniEnv,
        s: JString,
        is_copy: *mut JBoolean,
    ) -> *const JChar {
        let mock = &*(env as *const MockJniEnv);
        if mock.force_null_chars {
            return std::ptr::null();
        }
        if !is_copy.is_null() {
            *is_copy = 0;
        }
        *mock.active_pins.borrow_mut() += 1;
        let js = &*(s as *const MockJString);
        js.units.as_ptr()
    }

    unsafe extern "C" fn mock_release_string_chars(
        env: JniEnv,
        _s: JString,
        _chars: *const JChar,
    ) {
        let mock = &*(env as *const MockJniEnv);
        let mut pins = mock.active_pins.borrow_mut();
        assert!(*pins > 0, "ReleaseStringChars called without active pin");
        *pins -= 1;
    }

    unsafe extern "C" fn mock_exception_check(env: JniEnv) -> JBoolean {
        let mock = &*(env as *const MockJniEnv);
        if mock.pending_exception { 1 } else { 0 }
    }

    fn make_vtable() -> JniNativeInterface {
        JniNativeInterface {
            reserved0: std::ptr::null(),
            reserved1: std::ptr::null(),
            reserved2: std::ptr::null(),
            reserved3: std::ptr::null(),
            _pad1: [std::ptr::null(); 159],
            new_string: mock_new_string,
            get_string_length: mock_get_string_length,
            get_string_chars: mock_get_string_chars,
            release_string_chars: mock_release_string_chars,
            _pad2: [std::ptr::null(); 61],
            exception_check: mock_exception_check,
        }
    }

    unsafe fn free_mock_jstring(s: JString) {
        if !s.is_null() {
            drop(Box::from_raw(s as *mut MockJString));
        }
    }

    #[test]
    fn jni_vtable_indices_match_spec() {
        let vt = make_vtable();
        let base = &vt as *const JniNativeInterface as usize;
        let ptr_sz = std::mem::size_of::<*const c_void>();
        assert_eq!(
            (&vt.new_string as *const _ as usize - base) / ptr_sz,
            163
        );
        assert_eq!(
            (&vt.get_string_length as *const _ as usize - base) / ptr_sz,
            164
        );
        assert_eq!(
            (&vt.get_string_chars as *const _ as usize - base) / ptr_sz,
            165
        );
        assert_eq!(
            (&vt.release_string_chars as *const _ as usize - base) / ptr_sz,
            166
        );
        assert_eq!(
            (&vt.exception_check as *const _ as usize - base) / ptr_sz,
            228
        );
    }

    #[test]
    fn utf16_roundtrip_ascii_cjk_emoji_long_and_embedded_nul() {
        let vt = make_vtable();
        let mut mock = MockJniEnv {
            functions: &vt,
            strings: RefCell::new(Vec::new()),
            active_pins: RefCell::new(0),
            force_null_chars: false,
            force_neg_len: false,
            pending_exception: false,
        };
        let env = (&mut mock as *mut MockJniEnv) as JniEnv;

        let long_str = "a🚀漢".repeat(120);
        let cases = [
            "",
            "hello world 123",
            "日本語・中文・한국어",
            "🚀",
            "👨‍👩‍👧‍👦",
            "Launch 🚀 with 👨‍👩‍👧‍👦 in 東京!",
            "\0",
            "before\0middle\0after",
            "emoji🚀\0cjk漢\0end",
            long_str.as_str(),
        ];

        for &input in &cases {
            unsafe {
                let js = string_to_jstring(env, input);
                assert!(!js.is_null(), "NewString returned null for {:?}", input);
                let out = jstring_to_string(env, js).expect("jstring_to_string returned None");
                assert_eq!(out, input);
                assert_eq!(*mock.active_pins.borrow(), 0, "leaked GetStringChars pin");
                free_mock_jstring(js);
            }
        }
    }

    #[test]
    fn handles_nulls_and_error_paths_safely() {
        let vt = make_vtable();
        let mut mock = MockJniEnv {
            functions: &vt,
            strings: RefCell::new(Vec::new()),
            active_pins: RefCell::new(0),
            force_null_chars: false,
            force_neg_len: false,
            pending_exception: false,
        };
        let env = (&mut mock as *mut MockJniEnv) as JniEnv;

        unsafe {
            assert!(jstring_to_string(std::ptr::null_mut(), std::ptr::null_mut()).is_none());
            assert!(jstring_to_string(env, std::ptr::null_mut()).is_none());
            assert!(string_to_jstring(std::ptr::null_mut(), "hi").is_null());

            let js = string_to_jstring(env, "abc");
            mock.force_null_chars = true;
            assert!(jstring_to_string(env, js).is_none());
            assert_eq!(*mock.active_pins.borrow(), 0);

            mock.force_null_chars = false;
            mock.force_neg_len = true;
            assert!(jstring_to_string(env, js).is_none());
            assert_eq!(*mock.active_pins.borrow(), 0);

            // Pending JVM exception must short-circuit before calling NewString / GetStringChars
            mock.force_neg_len = false;
            mock.pending_exception = true;
            assert!(has_pending_exception(env));
            assert!(jstring_to_string(env, js).is_none());
            assert!(string_to_jstring(env, "blocked").is_null());
            assert_eq!(*mock.active_pins.borrow(), 0);
            mock.pending_exception = false;
            free_mock_jstring(js);

            mock.force_neg_len = false;
            let unpaired = Box::into_raw(Box::new(MockJString {
                units: vec![0xD83D, b'!' as u16].into_boxed_slice(),
            })) as JString;
            let decoded = jstring_to_string(env, unpaired).unwrap();
            assert_eq!(decoded, "\u{FFFD}!");
            assert_eq!(*mock.active_pins.borrow(), 0);
            free_mock_jstring(unpaired);
        }
    }
}
