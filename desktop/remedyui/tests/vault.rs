#![cfg(windows)]

use remedy_ui::{
    AppConfig,
    a11y::Role,
    input::{Key, KeyEvent, Modifiers},
    testing::TestApp,
};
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
    let screen: Vec<_> = app
        .reader_view()
        .iter()
        .filter_map(|node| node.name.clone())
        .collect();
    panic!("vault window did not reach the expected state: {screen:?}");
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
    println!("Vault calculator turn finished");
    let workspace = std::env::var("REMEDY_VAULT_HOST_WORKSPACE").expect("ordinary host fixture");
    app.find(Role::TextInput, "Host workspace path")
        .expect("host workspace input")
        .focus();
    app.type_text(&workspace);
    app.find(Role::TextInput, "Host tool request")
        .expect("host tool composer")
        .focus();
    app.type_text("Call workspace_read with path fixture.txt. Report the line you read.");
    assert!(app.press(Role::Button, "Read workspace with Studio"));
    println!("Requested the Ask mode workspace read");
    wait(&mut app, |app| {
        app.find(Role::Button, "Approve host tool").is_some()
    });
    assert!(!turn_saved(&app), "the turn has to wait for host approval");
    assert!(app.press(Role::Button, "Approve host tool"));
    println!("Approved the Ask mode workspace read");
    wait(&mut app, turn_saved);
    println!("Ask mode workspace read finished");
    let prompt = app
        .find(Role::TextInput, "Host tool request")
        .expect("host tool composer");
    prompt.focus();
    app.key(KeyEvent::press(Key::char('a')).with_modifiers(Modifiers::CTRL));
    app.type_text("Call workspace_read with path full.txt. Report the line you read.");
    assert!(app.press(Role::Button, "Read in Full mode"));
    println!("Requested the Full mode workspace read");
    wait(&mut app, |app| {
        assert!(app.find(Role::Button, "Approve host tool").is_none());
        turn_saved(app)
    });
    println!("Full mode workspace read finished without approval");
    assert!(app.press(Role::Button, "Alongside"));
    wait(&mut app, |app| {
        app.find(Role::TextInput, "Public HTTPS address").is_some()
    });
    assert!(app.press(Role::Button, "Studio"));
    wait(&mut app, |app| {
        app.reader_view().iter().any(|node| {
            node.name
                .as_deref()
                .is_some_and(|name| name.contains("Desktop note written after vault cutover"))
        })
    });
    assert!(app.press(Role::Button, "Google"));
    wait(&mut app, |app| {
        app.find(Role::Button, "Connect Google").is_some()
    });
    assert!(app.press(Role::Button, "Google"));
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

fn turn_saved(app: &TestApp) -> bool {
    app.reader_view()
        .iter()
        .any(|node| node.name.as_deref() == Some("Local Studio turn saved in the vault."))
}

fn wait_for_turn(app: &mut TestApp) {
    wait(app, turn_saved);
    assert!(
        app.reader_view().iter().any(|node| node
            .name
            .as_deref()
            .is_some_and(|text| text.starts_with("assistant") && text.contains("437"))),
        "a full local model reply should follow the saved calculator result"
    );
}
