#![cfg(windows)]

use remedy_ui::{AppConfig, a11y::Role, testing::TestApp};
use std::{
    thread,
    time::{Duration, Instant},
};

fn wait(app: &mut TestApp, mut condition: impl FnMut(&TestApp) -> bool) {
    let deadline = Instant::now() + Duration::from_secs(15);
    while Instant::now() < deadline {
        app.frames(2);
        if condition(app) {
            return;
        }
        thread::sleep(Duration::from_millis(20));
    }
    panic!("vault window did not reach the expected state");
}

#[test]
#[ignore = "requires the disposable Windows vault service and per-user machine registration"]
fn windows_vault_desktop_unlock_write_lock() {
    assert_eq!(std::env::var("REMEDY_VAULT_FIXTURE").as_deref(), Ok("1"));
    let mut app = TestApp::new(AppConfig::new("Remedy Vault fixture"), remedy_desktop::app);
    let password = app
        .find(Role::PasswordInput, "Vault passphrase")
        .expect("masked vault field");
    assert!(
        app.find(Role::Button, "Cross-account session fixture")
            .is_none()
    );
    password.focus();
    app.type_text("distinct fixture vault unlock phrase");
    assert!(app.press(Role::Button, "Unlock vault"));
    wait(&mut app, |app| {
        app.find(Role::Button, "Cross-account session fixture")
            .is_some()
    });
    assert!(app.press(Role::Button, "Cross-account session fixture"));
    wait(&mut app, |app| {
        app.reader_view().iter().any(|node| {
            node.name.as_deref() == Some("Cross-account session fixture")
                && node.role != Role::Button
        })
    });
    app.find(Role::TextInput, "Session note")
        .expect("session note field")
        .focus();
    app.type_text("Desktop note written after vault cutover");
    assert!(app.press(Role::Button, "Save note"));
    wait(&mut app, |app| {
        app.reader_view().iter().any(|node| {
            node.name
                .as_deref()
                .is_some_and(|text| text.contains("Desktop note written after vault cutover"))
                && node.role != Role::TextInput
        })
    });
    assert!(app.press(Role::Button, "Lock vault"));
    wait(&mut app, |app| {
        app.find(Role::PasswordInput, "Vault passphrase").is_some()
    });
    assert!(!app.reader_view().iter().any(|node| {
        node.name
            .as_deref()
            .is_some_and(|text| text.contains("Desktop note written after vault cutover"))
    }));
}
