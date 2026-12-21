use std::process::ExitCode;

fn main() -> ExitCode {
    let mut args = std::env::args().skip(1);
    let name = args.next().unwrap_or_default();
    if args.next().is_some() {
        eprintln!("usage: joat-hello [name]");
        return ExitCode::from(2);
    }
    println!("{}", joat_hello::greeting(&name));
    ExitCode::SUCCESS
}
