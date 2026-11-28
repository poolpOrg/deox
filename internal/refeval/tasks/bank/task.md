# Accounts, and errors as an enum

Write one file, `bank.dx`, a package with:

```
pub enum BankError {
    NoAccount(name: string)
    Insufficient(name: string, balance: int, wanted: int)
    Invalid(amount: int)  // an amount of zero or less
}

pub fn Bank.new() -> Bank
pub fn (b: mut Bank) open(name: string)                                   // a new account with a balance of 0; opening one that exists does nothing
pub fn (b: Bank) balance(name: string) -> Result[int, BankError]
pub fn (b: mut Bank) deposit(name: string, amount: int) -> Result[(), BankError]
pub fn (b: mut Bank) withdraw(name: string, amount: int) -> Result[(), BankError]
pub fn (b: mut Bank) transfer(from: string, to: string, amount: int) -> Result[(), BankError]
```

A failed operation changes nothing: a transfer to an account that
does not exist takes nothing from the first. The error is checked in
this order: the amount, then the source account, then the
destination, then the balance. `BankError` is an `Error` whose
messages are `no account NAME`, `NAME has BALANCE, wanted WANTED` and
`invalid amount AMOUNT`.
