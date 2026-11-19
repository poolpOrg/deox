import "strings"

struct Account {
    owner: string
    balance: int
}

enum Command {
    Deposit(amount: int)
    Withdraw(amount: int)
    Rename(to: string)
    Close
}

enum BankError {
    Insufficient(needed: int, available: int)
    BadAmount(text: string)
    UnknownCommand(word: string)
    Closed
}

fn (e: BankError) message() -> string {
    return match e {
        Insufficient(needed, available) => f"need {needed}, have {available}"
        BadAmount(text)      => f"{text} is not an amount"
        UnknownCommand(word) => f"unknown command {word}"
        Closed               => "the account is closed"
    }
}

fn (a: Account) describe() -> string { return f"{a.owner}: {a.balance}" }

fn (a: inout Account) apply(c: Command) -> Result[(), BankError] {
    match c {
        Deposit(amount)  => a.balance += amount
        Withdraw(amount) => {
            if amount > a.balance {
                return Err(BankError.Insufficient(needed: amount, available: a.balance))
            }
            a.balance -= amount
        }
        Rename(to)       => a.owner = to.copy()
        Close            => return Err(BankError.Closed)
    }
    return Ok(())
}

fn amount(text: string) -> Result[int, BankError] {
    let n = strings.parse_int(text) or return Err(BankError.BadAmount(text: text.copy()))
    if n <= 0 { return Err(BankError.BadAmount(text: text.copy())) }
    return Ok(n)
}

fn Command.parse(line: string) -> Result[Command, BankError] {
    let words = strings.split(line, " ")
    let verb = words.get(0) or ""
    let arg = words.get(1) or ""
    return match verb {
        "deposit"  => Ok(Command.Deposit(amount: amount(arg)?))
        "withdraw" => Ok(Command.Withdraw(amount: amount(arg)?))
        "rename"   => Ok(Command.Rename(to: arg.copy()))
        "close"    => Ok(Command.Close)
        other      => Err(BankError.UnknownCommand(word: other.copy()))
    }
}

fn run(a: inout Account, line: string) -> Result[(), BankError] {
    let c = Command.parse(line)?
    a.apply(c)?
    return Ok(())
}

fn main() {
    var acct = Account{ owner: "ada", balance: 100 }
    for line in ["deposit 50", "withdraw 500", "withdraw ten", "rename grace", "audit", "close"] {
        match run(&acct, line) {
            Ok(_)  => print(f"{line}: ok, {acct.describe()}")
            Err(e) => print(f"{line}: {e.message()}")
        }
    }

    let missing: Option[int] = None
    let n = missing or 7
    if let Some(v) = strings.parse_int("42") {
        print(f"parsed {v}, default {n}")
    }
}
