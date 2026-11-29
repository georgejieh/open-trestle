//! The recent repositories: their paths only, newest first, at most ten,
//! kept in recent.json in the app's config folder.

use std::fs;
use std::io;
use std::path::Path;

pub const LIMIT: usize = 10;
const FILE: &str = "recent.json";

/// Reads the list. A missing or damaged file is an empty list.
pub fn load(folder: &Path) -> Vec<String> {
    let paths = fs::read(folder.join(FILE))
        .ok()
        .and_then(|bytes| serde_json::from_slice::<Vec<String>>(&bytes).ok())
        .unwrap_or_default();
    let mut list = Vec::new();
    for path in paths {
        if Path::new(&path).is_absolute() && !list.contains(&path) && list.len() < LIMIT {
            list.push(path);
        }
    }
    list
}

/// Returns the list with path first.
pub fn with(list: &[String], path: &str) -> Vec<String> {
    let mut updated = vec![path.to_owned()];
    updated.extend(
        list.iter()
            .filter(|entry| *entry != path)
            .take(LIMIT - 1)
            .cloned(),
    );
    updated
}

/// Returns the list without path.
pub fn without(list: &[String], path: &str) -> Vec<String> {
    list.iter()
        .filter(|entry| *entry != path)
        .cloned()
        .collect()
}

/// The last part of path.
pub fn name(path: &str) -> String {
    Path::new(path).file_name().map_or_else(
        || path.to_owned(),
        |name| name.to_string_lossy().into_owned(),
    )
}

/// path with the home folder as ~.
pub fn place(path: &str, home: &Path) -> String {
    match Path::new(path).strip_prefix(home) {
        Ok(rest) if rest.as_os_str().is_empty() => "~".to_owned(),
        Ok(rest) => Path::new("~").join(rest).display().to_string(),
        Err(_) => path.to_owned(),
    }
}

pub fn save(folder: &Path, list: &[String]) -> io::Result<()> {
    fs::create_dir_all(folder)?;
    let partial = folder.join(format!("{FILE}.partial"));
    fs::write(&partial, serde_json::to_vec_pretty(list)?)?;
    fs::rename(partial, folder.join(FILE))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn absolute(name: &str) -> String {
        if cfg!(windows) {
            format!("C:\\{name}")
        } else {
            format!("/{name}")
        }
    }

    #[test]
    fn newest_first_without_duplicates_and_at_most_ten() {
        let mut list = Vec::new();
        for index in 0..12 {
            list = with(&list, &absolute(&format!("r{index}")));
        }
        list = with(&list, &absolute("r5"));
        assert_eq!(list.len(), LIMIT);
        assert_eq!(list[0], absolute("r5"));
        assert_eq!(list[1], absolute("r11"));
        assert_eq!(
            list.iter()
                .filter(|entry| **entry == absolute("r5"))
                .count(),
            1
        );
        assert!(!list.contains(&absolute("r1")));
        assert_eq!(without(&list, &absolute("r5"))[0], absolute("r11"));
    }

    #[test]
    fn names_and_places_a_path() {
        let home = absolute("home");
        let home = Path::new(&home);
        let inside = home.join("src").join("ledger");
        assert_eq!(name(&inside.display().to_string()), "ledger");
        assert_eq!(
            place(&inside.display().to_string(), home),
            Path::new("~")
                .join("src")
                .join("ledger")
                .display()
                .to_string()
        );
        assert_eq!(place(&home.display().to_string(), home), "~");
        assert_eq!(place(&absolute("homely"), home), absolute("homely"));
        let root = if cfg!(windows) { "C:\\" } else { "/" };
        assert_eq!(name(root), root);
    }

    #[test]
    fn saves_and_loads_and_ignores_bad_entries() {
        let folder =
            std::env::temp_dir().join(format!("open-trestle-recent-{}", std::process::id()));
        let _ = fs::remove_dir_all(&folder);
        assert!(load(&folder).is_empty());
        let list = vec![absolute("a"), absolute("b")];
        save(&folder, &list).unwrap();
        assert_eq!(load(&folder), list);

        let mut stored = vec!["relative".to_owned(), absolute("a"), absolute("a")];
        stored.extend((0..12).map(|index| absolute(&format!("x{index}"))));
        fs::write(folder.join(FILE), serde_json::to_vec(&stored).unwrap()).unwrap();
        let loaded = load(&folder);
        assert_eq!(loaded.len(), LIMIT);
        assert_eq!(loaded[0], absolute("a"));
        assert_eq!(loaded[1], absolute("x0"));

        fs::write(folder.join(FILE), b"not json").unwrap();
        assert!(load(&folder).is_empty());
        fs::remove_dir_all(&folder).unwrap();
    }
}
