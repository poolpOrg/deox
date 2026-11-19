import "os"
import "io"

fn show(what: string, r: Result[(), io.Error]) {
    match r {
        Ok(_)  => print(f"{what}: ok")
        Err(e) => print(f"{what}: {e.message()}")
    }
}

fn main() {
    show("remove", os.remove("/nonexistent/x"))
    show("chmod", os.chmod("/nonexistent/x", 0o644))
    show("rename", os.rename("/nonexistent/x", "/nonexistent/y"))
    show("rmdir", os.rmdir("/nonexistent/x"))
    show("chdir", os.chdir("/nonexistent/x"))
    match os.open("/nonexistent/x") { Ok(_) => print("open ok"), Err(e) => print(f"open: {e.message()}") }
    match os.create("/nonexistent/x") { Ok(_) => print("create ok"), Err(e) => print(f"create: {e.message()}") }
    match os.append("/nonexistent/x") { Ok(_) => print("append ok"), Err(e) => print(f"append: {e.message()}") }
    match os.list_dir("/nonexistent/x") { Ok(_) => print("list ok"), Err(e) => print(f"list: {e.message()}") }
}
