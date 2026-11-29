#![cfg(windows)]

use remedy_ui::{AppConfig, a11y::Role, testing::TestApp};
use std::{
    thread,
    time::{Duration, Instant},
};

fn wait(app: &mut TestApp, mut condition: impl FnMut(&TestApp) -> bool) {
    let deadline = Instant::now() + Duration::from_secs(110);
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
    app.find(Role::TextInput, "Studio message")
        .expect("protected Studio composer")
        .focus();
    app.type_text("Use multiply with left 19 and right 23. After the tool result, answer only with the number. Test reference VAULT-TURN-ONLY-97C1.");
    assert!(app.press(Role::Button, "Send with calculator"));
    wait_for_turn(&mut app);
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

fn wait_for_turn(app: &mut TestApp) {
    wait(app, |app| {
        app.reader_view().iter().any(|node| {
            node.name
                .as_deref()
                .is_some_and(|text| text == "Local Studio turn saved in the vault.")
        })
    });
    assert!(
        app.reader_view().iter().any(|node| node
            .name
            .as_deref()
            .is_some_and(|text| text.starts_with("assistant") && text.contains("437"))),
        "a full local model reply should follow the saved calculator result"
    );
}
