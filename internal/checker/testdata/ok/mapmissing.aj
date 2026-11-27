// m[k] on a key that is absent is a panic, as an index out of range
// is; get() is the lookup that answers None.
fn main() {
    mut ages = Map[string, int]()
    ages["ann"] = 30
    ages["ann"] += 1
    print(f"{ages["ann"]} {ages.get("bob") or -1}")
    ages["bob"] += 1
    print("not reached")
}
