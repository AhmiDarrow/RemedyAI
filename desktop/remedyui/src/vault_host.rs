//! Host tools run on the signed-in desktop. Neither the vault lease nor a
//! service-account capability is passed to these operations.
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use serde_json::{Value, json};
use std::{
    fs::File,
    io::{Read, Write},
    os::windows::process::CommandExt,
    path::{Path, PathBuf},
    process::{Command, Stdio},
    time::{Duration, Instant},
};
use url::{Host, Url};
use windows::{
    Win32::{
        Foundation::{CloseHandle, HANDLE},
        Security::{GetTokenInformation, TOKEN_ELEVATION, TOKEN_QUERY, TokenElevation},
        Storage::FileSystem::{GetFinalPathNameByHandleW, VOLUME_NAME_DOS},
        System::Threading::{CREATE_NO_WINDOW, GetCurrentProcess, OpenProcessToken},
        UI::{Shell::ShellExecuteW, WindowsAndMessaging::SW_SHOWNORMAL},
    },
    core::{PCWSTR, w},
};

#[derive(Clone, Deserialize)]
pub(crate) struct Request {
    pub id: String,
    pub name: String,
    pub args: Value,
}

#[derive(Serialize)]
pub(crate) struct Reply {
    output: String,
    error: String,
}

impl Reply {
    pub fn refused(reason: &str) -> Self {
        Self {
            output: String::new(),
            error: reason.into(),
        }
    }
}

pub(crate) fn execute(request: Request, workspace: &str) -> Reply {
    let outcome = ordinary_identity().and_then(|()| match request.name.as_str() {
        "workspace_read" => read_workspace(workspace, request.args),
        "workspace_git_status" => git_status(workspace, request.args),
        "workspace_write" | "workspace_edit" | "workspace_glob" | "workspace_grep"
        | "sandbox_command" => workspace_worker(&request.name, workspace, request.args),
        "alongside_fetch" => preview_page(request.args),
        "browser_open" => open_browser(request.args),
        "github_public_issue" => github_public_issue(request.args),
        _ => Err("The protected desktop did not advertise this host tool.".into()),
    });
    match outcome {
        Ok(output) => Reply {
            output,
            error: String::new(),
        },
        Err(error) => Reply::refused(&error),
    }
}

fn ordinary_identity() -> Result<(), String> {
    let mut token = HANDLE::default();
    let error = "Host tools require a standard, signed-in Windows process.";
    unsafe { OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut token) }.map_err(|_| error)?;
    let mut elevation = TOKEN_ELEVATION::default();
    let mut size = 0;
    let result = unsafe {
        GetTokenInformation(
            token,
            TokenElevation,
            Some((&mut elevation as *mut TOKEN_ELEVATION).cast()),
            std::mem::size_of::<TOKEN_ELEVATION>() as u32,
            &mut size,
        )
    };
    let _ = unsafe { CloseHandle(token) };
    if result.is_err() || elevation.TokenIsElevated != 0 {
        return Err(error.into());
    }
    Ok(())
}

fn args<T: DeserializeOwned>(value: Value) -> Result<T, String> {
    serde_json::from_value(value).map_err(|_| "The host tool arguments are invalid.".into())
}

fn workspace_root(raw: &str) -> Result<PathBuf, String> {
    let path = Path::new(raw.trim());
    if !path.is_absolute() {
        return Err(
            "Choose an absolute workspace folder before approving a file or Git tool.".into(),
        );
    }
    let canonical = path
        .canonicalize()
        .map_err(|_| "Cannot open the workspace folder.")?;
    if !canonical.is_dir() || canonical.parent().is_none() {
        return Err("Choose a workspace directory below the drive root.".into());
    }
    Ok(canonical)
}

fn read_workspace(workspace: &str, value: Value) -> Result<String, String> {
    use std::os::windows::io::AsRawHandle;
    #[derive(Deserialize)]
    #[serde(deny_unknown_fields)]
    struct Input {
        path: String,
    }
    let input: Input = args(value)?;
    let root = workspace_root(workspace)?;
    let rel = Path::new(&input.path);
    if rel.components().next().is_none() || rel.components().any(|part| {
        !matches!(part, std::path::Component::Normal(name) if !name.to_string_lossy().contains(':'))
    }) {
        return Err("The file must be a relative path inside the chosen workspace.".into());
    }
    let file = File::open(root.join(rel)).map_err(|_| "Could not open the workspace file.")?;
    // Verify where the *opened handle* points before reading any bytes.
    let mut name = [0u16; 32768];
    let len = unsafe {
        GetFinalPathNameByHandleW(HANDLE(file.as_raw_handle()), &mut name, VOLUME_NAME_DOS)
    };
    if len == 0 || len as usize >= name.len() {
        return Err("Could not verify the workspace file location.".into());
    }
    let actual =
        String::from_utf16(&name[..len as usize]).map_err(|_| "Invalid workspace path.")?;
    if !Path::new(&actual).starts_with(&root)
        || !file
            .metadata()
            .map_err(|_| "Could not inspect the workspace file.")?
            .is_file()
    {
        return Err("The opened file is outside the chosen workspace.".into());
    }
    let mut body = Vec::new();
    file.take(24 << 10)
        .read_to_end(&mut body)
        .map_err(|_| "Could not read the workspace file.")?;
    String::from_utf8(body).map_err(|_| "The selected file is not UTF-8 text.".into())
}

fn workspace_worker(tool: &str, workspace: &str, args: Value) -> Result<String, String> {
    let desktop =
        std::env::current_exe().map_err(|_| "Cannot locate the protected workspace worker.")?;
    let worker = desktop.with_file_name("remedy-runtime.exe");
    let binding = if matches!(tool, "sandbox_command" | "alongside_fetch") {
        PathBuf::new()
    } else {
        workspace_root(workspace)?
    };
    let input = serde_json::to_vec(&json!({"tool":tool, "workspace":binding, "args":args}))
        .map_err(|_| "Could not encode the workspace request.")?;
    let mut child = Command::new(worker)
        .creation_flags(CREATE_NO_WINDOW.0)
        .arg("--vault-workspace")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|_| "Could not start the protected workspace worker.")?;
    let mut stdin = child.stdin.take().expect("piped worker stdin");
    let stdout = child.stdout.take().expect("piped worker stdout");
    let send = std::thread::spawn(move || stdin.write_all(&input));
    let capture = std::thread::spawn(move || {
        let mut retained = Vec::new();
        let mut source = stdout.take((24 << 10) + 1);
        source.read_to_end(&mut retained).map(|_| retained)
    });
    let deadline = Instant::now() + Duration::from_secs(28);
    let status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(20)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return Err("The protected workspace worker did not finish in time.".into());
            }
        }
    };
    let _ = send.join();
    let bytes = capture
        .join()
        .map_err(|_| "Workspace output capture failed.")?
        .map_err(|_| "Workspace output capture failed.")?;
    if bytes.len() > 24 << 10 {
        return Err("The result exceeded the protected tool output limit.".into());
    }
    let response: Value =
        serde_json::from_slice(&bytes).map_err(|_| "Invalid protected workspace response.")?;
    if !status.success() {
        return Err(response
            .get("worker_error")
            .and_then(Value::as_str)
            .unwrap_or("The workspace action failed.")
            .to_owned());
    }
    Ok(response.to_string())
}

fn git_for_windows() -> Option<PathBuf> {
    std::env::var_os("ProgramFiles")
        .map(PathBuf::from)
        .map(|p| p.join("Git").join("cmd").join("git.exe"))
        .filter(|path| path.is_file())
}

fn git_status(workspace: &str, value: Value) -> Result<String, String> {
    if !value.as_object().is_some_and(|obj| obj.is_empty()) {
        return Err("Git status takes no model-supplied options.".into());
    }
    let root = workspace_root(workspace)?;
    let git = git_for_windows().ok_or("Git for Windows could not be found.")?;
    let mut child = Command::new(git)
        .creation_flags(CREATE_NO_WINDOW.0)
        .current_dir(root)
        .args([
            "--no-optional-locks",
            "-c",
            "core.fsmonitor=false",
            "status",
            "--short",
            "--untracked-files=no",
            "--ignore-submodules=all",
        ])
        .env_remove("GIT_DIR")
        .env_remove("GIT_WORK_TREE")
        .env("GIT_CONFIG_NOSYSTEM", "1")
        .env("GIT_CONFIG_GLOBAL", "NUL")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|_| "Could not start Git status.")?;
    let stdout = child.stdout.take().ok_or("Could not capture Git status.")?;
    let output = std::thread::spawn(move || {
        let mut bytes = Vec::new();
        stdout.take(24 << 10).read_to_end(&mut bytes).map(|_| bytes)
    });
    let deadline = Instant::now() + Duration::from_secs(10);
    let status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(20)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return Err("Git status timed out or lost its process handle.".into());
            }
        }
    };
    let bytes = output
        .join()
        .map_err(|_| "Git output capture failed.")?
        .map_err(|_| "Git output capture failed.")?;
    if !status.success() {
        return Err("Git status failed in the selected workspace.".into());
    }
    if bytes.is_empty() {
        return Ok("No tracked changes.".into());
    }
    Ok(String::from_utf8_lossy(&bytes).into_owned())
}

fn browser_url(value: Value) -> Result<Url, String> {
    #[derive(Deserialize)]
    #[serde(deny_unknown_fields)]
    struct Input {
        url: String,
    }
    let input: Input = args(value)?;
    let url = Url::parse(&input.url).map_err(|_| "Invalid browser address.")?;
    if url.scheme() != "https"
        || !url.username().is_empty()
        || url.password().is_some()
        || !matches!(url.host(), Some(Host::Domain(name)) if name.contains('.') && !name.ends_with(".localhost"))
    {
        return Err("The browser tool requires an HTTPS site address.".into());
    }
    Ok(url)
}

pub(crate) fn preview_page(value: Value) -> Result<String, String> {
    ordinary_identity()?;
    let url = browser_url(value)?;
    workspace_worker("alongside_fetch", "", json!({"url":url.as_str()}))
}

pub(crate) fn open_google_sign_in(address: &str) -> Result<(), String> {
    let uri = browser_url(json!({"url":address}))?;
    if uri.host_str() != Some("accounts.google.com")
        || uri.port_or_known_default() != Some(443)
        || uri.path() != "/o/oauth2/v2/auth"
    {
        return Err("The protected Google sign-in address is invalid.".into());
    }
    open_browser(json!({"url":address})).map(|_| ())
}

fn open_browser(value: Value) -> Result<String, String> {
    let url = browser_url(value)?;
    let target: Vec<u16> = url.as_str().encode_utf16().chain([0]).collect();
    let status = unsafe {
        ShellExecuteW(
            None,
            w!("open"),
            PCWSTR(target.as_ptr()),
            PCWSTR::null(),
            PCWSTR::null(),
            SW_SHOWNORMAL,
        )
    };
    if status.0 as isize <= 32 {
        return Err("Windows could not open the approved browser address.".into());
    }
    Ok("Opened the approved address in the signed-in user's browser.".into())
}

fn github_issue_url(value: Value) -> Result<(String, u32), String> {
    #[derive(Deserialize)]
    #[serde(deny_unknown_fields)]
    struct Input {
        owner: String,
        repository: String,
        number: String,
    }
    let input: Input = args(value)?;
    let component = |s: &str| {
        !s.is_empty()
            && s.len() <= 100
            && s != "."
            && s != ".."
            && s.bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"_.-".contains(&b))
    };
    let number: u32 = input
        .number
        .parse()
        .map_err(|_| "Invalid GitHub issue number.")?;
    if number == 0 || !component(&input.owner) || !component(&input.repository) {
        return Err("Invalid GitHub repository or issue number.".into());
    }
    Ok((
        format!(
            "https://api.github.com/repos/{}/{}/issues/{number}",
            input.owner, input.repository
        ),
        number,
    ))
}

fn github_public_issue(value: Value) -> Result<String, String> {
    let (url, number) = github_issue_url(value)?;
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .proxy(None)
        .max_redirects(0)
        .timeout_global(Some(Duration::from_secs(12)))
        .build()
        .into();
    let issue: Value = agent
        .get(&url)
        .header("User-Agent", "RemedyAI")
        .header("X-GitHub-Api-Version", "2022-11-28")
        .header("Accept", "application/vnd.github+json")
        .call()
        .map_err(|_| "GitHub did not return a public issue.")?
        .body_mut()
        .with_config()
        .limit(96 << 10)
        .read_json()
        .map_err(|_| "Invalid public issue response.")?;
    let short = |value: &Value, limit: usize| {
        value
            .as_str()
            .unwrap_or_default()
            .chars()
            .take(limit)
            .collect::<String>()
    };
    Ok(json!({"number":number, "title":short(&issue["title"], 512),
        "state":short(&issue["state"], 64), "body":short(&issue["body"], 4096)})
    .to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn host_workspace_read_enforces_the_selected_directory() {
        let root =
            std::env::temp_dir().join(format!("remedy-vault-host-test-{}", std::process::id()));
        let workspace = root.join("workspace");
        std::fs::create_dir_all(&workspace).unwrap();
        std::fs::write(workspace.join("hello.txt"), "workspace evidence").unwrap();
        let outside = root.join("outside.txt");
        std::fs::write(&outside, "outside evidence").unwrap();
        let workspace = workspace.to_str().unwrap();
        assert_eq!(
            read_workspace(workspace, json!({"path":"hello.txt"})).unwrap(),
            "workspace evidence"
        );
        for path in [
            "../outside.txt",
            "hello.txt:secret",
            outside.to_str().unwrap(),
        ] {
            assert!(read_workspace(workspace, json!({"path":path})).is_err());
        }
        std::fs::remove_file(outside).unwrap();
        std::fs::remove_file(Path::new(workspace).join("hello.txt")).unwrap();
        std::fs::remove_dir(workspace).unwrap();
        std::fs::remove_dir(root).unwrap();
    }

    #[test]
    #[ignore = "requires Git for Windows at its standard install location"]
    fn host_git_status_runs_in_the_selected_workspace() {
        let place =
            std::env::temp_dir().join(format!("remedy-vault-git-test-{}", std::process::id()));
        std::fs::create_dir(&place).unwrap();
        let git = git_for_windows().expect("standard Git for Windows install");
        let run = |args: &[&str]| {
            let status = Command::new(&git)
                .current_dir(&place)
                .creation_flags(CREATE_NO_WINDOW.0)
                .args(args)
                .status()
                .unwrap();
            assert!(status.success());
        };
        run(&["init", "--quiet"]);
        std::fs::write(place.join("sample.txt"), "git status fixture").unwrap();
        run(&["add", "--", "sample.txt"]);
        let actual = git_status(place.to_str().unwrap(), json!({}));
        std::fs::remove_dir_all(place).unwrap();
        assert_eq!(actual.unwrap().trim(), "A  sample.txt");
    }

    #[test]
    fn host_browser_only_accepts_https_host_addresses() {
        assert!(browser_url(json!({"url":"https://example.com/resource"})).is_ok());
        for url in [
            "file:///C:/private.txt",
            "http://example.com",
            "https://me:pass@example.com",
            "https://127.0.0.1",
        ] {
            assert!(browser_url(json!({"url":url})).is_err());
        }
    }

    #[test]
    fn host_connector_constructs_only_a_public_issue_request() {
        let address =
            github_issue_url(json!({"owner":"example","repository":"test","number":"42"})).unwrap();
        assert_eq!(
            address,
            (
                "https://api.github.com/repos/example/test/issues/42".into(),
                42
            )
        );
        for repository in ["../user", "test%2fsettings", "test?other=1"] {
            assert!(
                github_issue_url(json!({"owner":"example","repository":repository,"number":"42"}))
                    .is_err()
            );
        }
    }
}
