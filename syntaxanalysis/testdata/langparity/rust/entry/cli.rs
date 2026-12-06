use clap::{Parser, Subcommand};

#[derive(Parser)]
#[command(name = "ledger", version)]
struct Cli {
    #[command(subcommand)]
    command: Commands,
}

#[derive(Subcommand)]
enum Commands {
    Add { amount: i64 },
}

#[derive(Parser)]
#[command(version, about)]
struct Report {
    path: String,
}

fn main() {
    let cli = Cli::parse();
    match cli.command {
        Commands::Add { amount } => println!("{amount}"),
    }
}
