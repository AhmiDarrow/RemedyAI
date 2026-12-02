//! Every locale has exactly en-US's keys, with the same variables and references.
//!
//! Plain text parsing of the `.ftl` files: no engine, so it runs fast and names
//! the key that is wrong.

use std::collections::{BTreeMap, BTreeSet};

const LOCALES: [(&str, &str); 11] = [
    ("en-US", include_str!("../i18n/en-US.ftl")),
    ("de", include_str!("../i18n/de.ftl")),
    ("es", include_str!("../i18n/es.ftl")),
    ("fr", include_str!("../i18n/fr.ftl")),
    ("it", include_str!("../i18n/it.ftl")),
    ("ja", include_str!("../i18n/ja.ftl")),
    ("ko", include_str!("../i18n/ko.ftl")),
    ("pl", include_str!("../i18n/pl.ftl")),
    ("pt", include_str!("../i18n/pt.ftl")),
    ("ru", include_str!("../i18n/ru.ftl")),
    ("zh-Hans", include_str!("../i18n/zh-Hans.ftl")),
];

/// `key` (or `key.attribute`) to the sorted `$variables` and `{ message }` / `{ -term }`
/// references its text uses.
fn catalog(src: &str) -> BTreeMap<String, BTreeSet<String>> {
    let mut out: BTreeMap<String, BTreeSet<String>> = BTreeMap::new();
    let mut current: Option<String> = None;
    let mut message = String::new();
    for line in src.lines() {
        let starts_key = line
            .chars()
            .next()
            .is_some_and(|c| c.is_ascii_alphabetic() || c == '-');
        if starts_key && let Some((key, rest)) = line.split_once('=') {
            message = key.trim().to_string();
            current = Some(message.clone());
            out.entry(message.clone()).or_default().extend(refs(rest));
            continue;
        }
        let trimmed = line.trim_start();
        if line.starts_with(' ') && trimmed.starts_with('.') && trimmed.contains('=') {
            let (attr, rest) = trimmed.split_once('=').unwrap();
            let id = format!("{message}{}", attr.trim());
            current = Some(id.clone());
            out.entry(id).or_default().extend(refs(rest));
            continue;
        }
        if let Some(id) = &current
            && line.starts_with(' ')
        {
            out.get_mut(id).unwrap().extend(refs(line));
        } else if !line.starts_with(' ') {
            current = None;
        }
    }
    out
}

fn refs(text: &str) -> BTreeSet<String> {
    let mut found = BTreeSet::new();
    let bytes: Vec<char> = text.chars().collect();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == '$' {
            let name: String = bytes[i + 1..]
                .iter()
                .take_while(|c| c.is_ascii_alphanumeric() || **c == '-' || **c == '_')
                .collect();
            if !name.is_empty() {
                found.insert(format!("${name}"));
            }
        } else if bytes[i] == '{' {
            let end = bytes[i..].iter().position(|c| *c == '}').map_or(bytes.len(), |p| i + p);
            let inner: String = bytes[i + 1..end].iter().collect();
            let inner = inner.trim();
            let id = inner.split(|c: char| c.is_whitespace() || c == '.').next().unwrap_or("");
            if id.chars().next().is_some_and(|c| c.is_ascii_alphabetic() || c == '-')
                && id.chars().all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_')
            {
                found.insert(format!("{{{id}}}"));
            }
        }
        i += 1;
    }
    found
}

#[test]
fn every_locale_has_exactly_the_en_us_keys() {
    let en = catalog(LOCALES[0].1);
    assert!(en.len() > 100, "en-US parsed to {} keys", en.len());
    let mut problems = Vec::new();
    for (name, src) in &LOCALES[1..] {
        let other = catalog(src);
        for key in en.keys().filter(|k| !other.contains_key(*k)) {
            problems.push(format!("{name}: missing `{key}`"));
        }
        for key in other.keys().filter(|k| !en.contains_key(*k)) {
            problems.push(format!("{name}: `{key}` is not in en-US"));
        }
    }
    assert!(problems.is_empty(), "{}", problems.join("\n"));
}

#[test]
fn placeables_match_en_us() {
    let en = catalog(LOCALES[0].1);
    let mut problems = Vec::new();
    for (name, src) in &LOCALES[1..] {
        for (key, vars) in catalog(src) {
            if let Some(want) = en.get(&key)
                && *want != vars
            {
                problems.push(format!("{name}: `{key}` uses {vars:?}, en-US uses {want:?}"));
            }
        }
    }
    assert!(problems.is_empty(), "{}", problems.join("\n"));
}

#[test]
fn locale_files_are_lf() {
    for (name, src) in LOCALES {
        assert!(!src.contains('\r'), "{name}.ftl has CR characters");
    }
}
