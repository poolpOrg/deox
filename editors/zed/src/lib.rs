//! The Zed extension for deoxlang. All it has to say is how the
//! language server is started: `deox lsp`, with the `deox` found on
//! the PATH of the worktree's shell, or the one named in the settings:
//!
//!   "lsp": { "deox": { "binary": { "path": "/path/to/deox" } } }

use zed_extension_api::{self as zed, settings::LspSettings, LanguageServerId, Result};

struct Deox;

impl zed::Extension for Deox {
    fn new() -> Self {
        Deox
    }

    fn language_server_command(
        &mut self,
        id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<zed::Command> {
        let configured = LspSettings::for_worktree(id.as_ref(), worktree)
            .ok()
            .and_then(|s| s.binary)
            .and_then(|b| b.path);
        let command = match configured.or_else(|| worktree.which("deox")) {
            Some(path) => path,
            None => {
                return Err(
                    "deox is not on the PATH: install it, or set lsp.deox.binary.path".into(),
                )
            }
        };
        Ok(zed::Command {
            command,
            args: vec!["lsp".into()],
            env: worktree.shell_env(),
        })
    }

    fn language_server_workspace_configuration(
        &mut self,
        id: &LanguageServerId,
        worktree: &zed::Worktree,
    ) -> Result<Option<zed::serde_json::Value>> {
        // What the user wrote under lsp.deox.settings goes to the
        // server as it is: {"target": "windows/amd64"}, for instance.
        Ok(LspSettings::for_worktree(id.as_ref(), worktree)
            .ok()
            .and_then(|s| s.settings))
    }
}

zed::register_extension!(Deox);
