//! Runs the real binary, the way a user would.
use std::process::Command;

fn run(args: &[&str]) -> std::process::Output {
    Command::new(env!("CARGO_BIN_EXE_joat-hello"))
        .args(args)
        .output()
        .expect("the binary starts")
}

#[test]
fn prints_the_greeting() {
    let out = run(&["Ada"]);
    assert!(out.status.success());
    assert_eq!(String::from_utf8_lossy(&out.stdout), "Hello, Ada!\n");
}

#[test]
fn no_argument_greets_the_world() {
    let out = run(&[]);
    assert!(out.status.success());
    assert_eq!(String::from_utf8_lossy(&out.stdout), "Hello, world!\n");
}

#[test]
fn two_arguments_is_a_usage_error() {
    let out = run(&["a", "b"]);
    assert_eq!(out.status.code(), Some(2));
    assert!(out.stdout.is_empty());
    assert!(String::from_utf8_lossy(&out.stderr).contains("usage:"));
}

#[cfg(unix)]
#[test]
fn an_argument_that_is_not_utf8_does_not_panic() {
    use std::ffi::OsStr;
    use std::os::unix::ffi::OsStrExt;
    let out = Command::new(env!("CARGO_BIN_EXE_joat-hello"))
        .arg(OsStr::from_bytes(b"Ad\xffa"))
        .output()
        .expect("the binary starts");
    assert!(out.status.success());
    assert_eq!(
        String::from_utf8_lossy(&out.stdout),
        "Hello, Ad\u{fffd}a!\n"
    );
}
