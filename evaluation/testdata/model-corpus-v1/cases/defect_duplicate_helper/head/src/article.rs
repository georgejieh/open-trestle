use crate::text::slugify;

pub struct Article {
    pub title: String,
    pub body: String,
    pub year: u16,
}

impl Article {
    /// Returns the file name the article is published under.
    pub fn file_name(&self) -> String {
        format!("{}.html", slugify(&self.title))
    }

    /// Returns the path the article is served under.
    pub fn url_path(&self) -> String {
        format!("/posts/{}/{}/", self.year, url_slug(&self.title))
    }
}

fn url_slug(title: &str) -> String {
    let mut slug = String::new();
    for word in title.split(|c: char| !c.is_alphanumeric()) {
        if word.is_empty() {
            continue;
        }
        if !slug.is_empty() {
            slug.push('-');
        }
        slug.push_str(&word.to_lowercase());
    }
    slug
}
