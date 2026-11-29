//! Capture the desktop to Chrome trace JSON with a trace-specific data directory.

use std::path::PathBuf;
use std::time::Duration;

use remedy_ui::devtools::Recorder;
use remedy_ui::{AppConfig, Edition, RendererChoice};

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let mut args = std::env::args_os().skip(1);
    let path = args
        .next()
        .map(PathBuf::from)
        .ok_or("usage: startup_trace <output.json> [cpu|gpu] [seconds]")?;
    let mode = args.next();
    let fullscreen = mode.is_some();
    let renderer = match mode.as_deref().and_then(std::ffi::OsStr::to_str) {
        Some("cpu") => RendererChoice::Cpu,
        Some("gpu") | None => RendererChoice::Gpu,
        Some(_) => return Err("renderer must be cpu or gpu".into()),
    };
    let seconds = args
        .next()
        .map(|arg| arg.to_string_lossy().parse::<u64>())
        .transpose()?
        .unwrap_or(45);
    let recorder = Recorder::install().map_err(|err| format!("{err:?}"))?;
    recorder.start_cpu_capture();
    let mut config = AppConfig::new("Remedy Desktop Startup Trace")
        .edition(Edition::E2026)
        .app_id("com.remedy.desktop.startup-trace")
        .data_dir(path.with_extension("data"));
    config.renderer = renderer;
    let result = remedy_ui::run(config, move |app| {
        let exit = app.clone();
        app.after(Duration::from_secs(seconds), move || exit.quit_now());
        remedy_desktop::app(app);
        if fullscreen && let Some(window) = app.windows().first() {
            window.set_fullscreen(true);
        }
    });
    recorder.stop_capture().write(&path)?;
    result.map_err(|err| format!("{err:?}"))?;
    Ok(())
}
