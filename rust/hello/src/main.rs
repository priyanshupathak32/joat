use std::process::ExitCode;

fn main() -> ExitCode {
    // args_os, not args: an argument that is not valid Unicode must not panic.
    let mut args = std::env::args_os().skip(1);
    let name = args
        .next()
        .map(|a| a.to_string_lossy().into_owned())
        .unwrap_or_default();
    if args.next().is_some() {
        eprintln!("usage: joat-hello [name]");
        return ExitCode::from(2);
    }
    println!("{}", joat_hello::greeting(&name));
    ExitCode::SUCCESS
}


fn   _ugly( ) {   }
