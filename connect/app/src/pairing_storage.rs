use std::fs;
use std::io;
use std::path::{Path, PathBuf};

/// Resolve pairing storage before the Android activity starts its link.
pub(crate) fn android_key_file(files: &Path) -> io::Result<PathBuf> {
    // RemedyUI returns Android's getFilesDir() here. Its sibling is the directory
    // returned by getNoBackupFilesDir(), which Android excludes from backup and transfer.
    let no_backup = files
        .parent()
        .filter(|_| files.is_absolute() && files.ends_with("files"))
        .ok_or_else(|| {
            io::Error::new(
                io::ErrorKind::InvalidInput,
                "missing Android files directory",
            )
        })?
        .join("no_backup");
    let mut dir = fs::DirBuilder::new();
    #[cfg(unix)]
    {
        use std::os::unix::fs::DirBuilderExt;
        dir.mode(0o700);
    }
    dir.recursive(true).create(&no_backup)?;
    let key_file = no_backup.join("connect.json");
    let legacy = files.join("connect.json");

    if key_file.try_exists()? {
        // The current identity takes precedence over a legacy copy restored by Android.
        match fs::remove_file(&legacy) {
            Ok(()) => {}
            Err(err) if err.kind() == io::ErrorKind::NotFound => {}
            Err(err) => return Err(err),
        }
    } else if legacy.try_exists()? {
        // The app has one activity in one process. Move its identity before creating
        // the Link so the file stays intact if the process is interrupted.
        fs::rename(&legacy, &key_file)?;
    }
    Ok(key_file)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::{SystemTime, UNIX_EPOCH};

    struct AppDirs(PathBuf);

    impl AppDirs {
        fn new() -> Self {
            let now = SystemTime::now().duration_since(UNIX_EPOCH).unwrap();
            let root = std::env::temp_dir().join(format!(
                "remedy-connect-storage-{}-{}",
                std::process::id(),
                now.as_nanos()
            ));
            fs::create_dir(&root).unwrap();
            fs::create_dir(root.join("files")).unwrap();
            Self(root)
        }

        fn files(&self) -> PathBuf {
            self.0.join("files")
        }
    }

    impl Drop for AppDirs {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.0);
        }
    }

    #[test]
    fn new_pairings_use_no_backup_storage() {
        let app = AppDirs::new();
        let key_file = android_key_file(&app.files()).unwrap();
        assert_eq!(key_file, app.0.join("no_backup/connect.json"));
        assert!(key_file.parent().unwrap().is_dir());
        assert!(!key_file.exists());
        assert!(android_key_file(Path::new("files")).is_err());
        assert!(android_key_file(&app.0).is_err());
    }

    #[test]
    fn legacy_pairing_moves_once_and_a_restored_copy_cannot_replace_it() {
        let app = AppDirs::new();
        let legacy = app.files().join("connect.json");
        fs::write(&legacy, b"existing pairing").unwrap();

        let key_file = android_key_file(&app.files()).unwrap();
        assert!(!legacy.exists());
        assert_eq!(fs::read(&key_file).unwrap(), b"existing pairing");

        fs::write(&legacy, b"older pairing restored by Android").unwrap();
        assert_eq!(android_key_file(&app.files()).unwrap(), key_file);
        assert!(!legacy.exists());
        assert_eq!(fs::read(&key_file).unwrap(), b"existing pairing");
    }
}
