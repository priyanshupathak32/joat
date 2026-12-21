//! The smallest useful library: it exists so the Rust toolchain (format, lint, build, test)
//! is proven end to end before any real Rust component is written (ADR 0009, ADR 0021).

/// Returns the greeting for `name`. Surrounding whitespace is ignored, and a name that is
/// empty after trimming greets the world.
///
/// ```
/// assert_eq!(joat_hello::greeting("Ada"), "Hello, Ada!");
/// assert_eq!(joat_hello::greeting("  "), "Hello, world!");
/// ```
pub fn greeting(name: &str) -> String {
    let name = name.trim();
    if name.is_empty() {
        "Hello, world!".to_string()
    } else {
        format!("Hello, {name}!")
    }
}

#[cfg(test)]
mod tests {
    use super::greeting;

    #[test]
    fn greets_a_name() {
        assert_eq!(greeting("Ada"), "Hello, Ada!");
    }

    #[test]
    fn trims_whitespace() {
        assert_eq!(greeting("  Ada\t\n"), "Hello, Ada!");
    }

    #[test]
    fn empty_or_blank_greets_the_world() {
        assert_eq!(greeting(""), "Hello, world!");
        assert_eq!(greeting(" \t "), "Hello, world!");
    }

    #[test]
    fn keeps_unicode_intact() {
        assert_eq!(greeting("Zoë"), "Hello, Zoë!");
    }
}
