#[allow(unused_imports)]
pub use agy_common::json::*;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn enforces_max_nesting_depth_without_stack_overflow() {
        let ok_arr = format!("{}{}", "[".repeat(MAX_JSON_DEPTH), "]".repeat(MAX_JSON_DEPTH));
        assert!(parse(&ok_arr).is_ok());

        let deep_arr = format!(
            "{}{}",
            "[".repeat(MAX_JSON_DEPTH + 1),
            "]".repeat(MAX_JSON_DEPTH + 1)
        );
        let err = parse(&deep_arr).unwrap_err();
        assert!(err.contains("nesting depth"), "unexpected err: {}", err);

        let deep_obj = format!(
            "{}1{}",
            "{\"a\":".repeat(MAX_JSON_DEPTH + 1),
            "}".repeat(MAX_JSON_DEPTH + 1)
        );
        let err_obj = parse(&deep_obj).unwrap_err();
        assert!(err_obj.contains("nesting depth"), "unexpected err: {}", err_obj);

        let huge = "[".repeat(10_000);
        assert!(parse(&huge).is_err());
    }
}
