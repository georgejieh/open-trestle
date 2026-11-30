//! Which `trestle ui` the window is starting or showing.
//!
//! A child belongs to the session from the moment it is started until the
//! session hands it out to be stopped. The app makes each change together
//! with what follows from it, such as the page it shows, under one lock.

use std::io;

use crate::Problem;

/// S is the child: a running `trestle ui`.
pub struct Session<S> {
    /// How many starts there were. The number of a start is its id.
    starts: u64,
    /// Counts how often the window left the bundled page. Tauri's script
    /// sends a command again when the page goes away before its answer, so a
    /// page may ask for a start only during the visit it was loaded in.
    visit: u64,
    start: Option<Start<S>>,
    /// The child whose page the window shows, with the id of its start.
    shown: Option<(u64, S)>,
    /// Shown on the bundled page the next time it loads.
    notice: Option<Problem>,
}

struct Start<S> {
    id: u64,
    child: Option<S>,
    /// Set when the child printed its address and then stopped on its own.
    ended: Option<Problem>,
    /// The bundled page loaded again, so the page that asked is gone.
    reloaded: bool,
}

pub enum Ready<S> {
    /// The window shows the child now, in place of the one given, if any.
    Shown(Option<S>),
    /// The child has already stopped.
    Ended(Problem),
    /// The start was dropped meanwhile.
    Dropped,
}

/// What is left to do after a failed start.
pub struct Failed<S> {
    pub child: Option<S>,
    /// The page that asked is gone, so the bundled page has to load again to
    /// show what went wrong.
    pub reload: bool,
}

/// The children a session gave up.
pub struct Dropped<S> {
    pub starting: Option<S>,
    pub shown: Option<S>,
}

impl<S> Default for Session<S> {
    fn default() -> Self {
        Session {
            starts: 0,
            visit: 0,
            start: None,
            shown: None,
            notice: None,
        }
    }
}

impl<S> Session<S> {
    pub fn visit(&self) -> u64 {
        self.visit
    }

    /// Reports whether a page of the visit may ask for a start.
    pub fn may_begin(&self, visit: u64) -> bool {
        self.start.is_none() && self.visit == visit
    }

    /// Begins a start and returns its id, unless another is in progress or
    /// the page of the visit that asks is gone.
    pub fn begin(&mut self, visit: u64) -> Option<u64> {
        if !self.may_begin(visit) {
            return None;
        }
        self.starts += 1;
        self.start = Some(Start {
            id: self.starts,
            child: None,
            ended: None,
            reloaded: false,
        });
        Some(self.starts)
    }

    fn starting(&mut self, id: u64) -> Option<&mut Start<S>> {
        self.start.as_mut().filter(|start| start.id == id)
    }

    /// Starts the child with spawn and keeps it. None means the start was
    /// dropped, and then nothing is spawned.
    pub fn spawn<O>(
        &mut self,
        id: u64,
        spawn: impl FnOnce() -> io::Result<(S, O)>,
    ) -> io::Result<Option<O>> {
        let Some(start) = self.starting(id) else {
            return Ok(None);
        };
        let (child, output) = spawn()?;
        start.child = Some(child);
        Ok(Some(output))
    }

    /// Hands out the child of a start, which stays in progress until it has
    /// failed.
    pub fn take_child(&mut self, id: u64) -> Option<S> {
        self.starting(id)?.child.take()
    }

    /// Ends a start whose child printed its address.
    pub fn ready(&mut self, id: u64) -> Ready<S> {
        let Some(start) = self.starting(id) else {
            return Ready::Dropped;
        };
        if let Some(problem) = start.ended.take() {
            return Ready::Ended(problem);
        }
        let Some(child) = start.child.take() else {
            return Ready::Dropped;
        };
        self.start = None;
        self.visit += 1;
        Ready::Shown(self.shown.replace((id, child)).map(|(_, child)| child))
    }

    /// Ends a start that failed and keeps the problem for the bundled page.
    /// None means the start was dropped.
    pub fn failed(&mut self, id: u64, problem: Problem) -> Option<Failed<S>> {
        self.starting(id)?;
        let start = self.start.take()?;
        self.notice = Some(problem);
        Some(Failed {
            child: start.child,
            reload: start.reloaded,
        })
    }

    /// Called when a child that printed its address stops on its own. Returns
    /// it when the window shows it.
    pub fn exited(&mut self, id: u64, problem: Problem) -> Option<S> {
        if let Some(start) = self.starting(id) {
            start.ended = Some(problem);
            return None;
        }
        let (_, child) = self.shown.take_if(|(shown, _)| *shown == id)?;
        self.notice = Some(problem);
        Some(child)
    }

    /// Drops the start in progress and the child the window shows.
    pub fn leave(&mut self) -> Dropped<S> {
        self.visit += 1;
        Dropped {
            starting: self.start.take().and_then(|start| start.child),
            shown: self.shown.take().map(|(_, child)| child),
        }
    }

    /// Called when the bundled page loads. Returns what it has to show.
    pub fn loaded(&mut self) -> Option<Problem> {
        if let Some(start) = &mut self.start {
            start.reloaded = true;
        }
        self.notice.take()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn problem(title: &str) -> Problem {
        Problem::new(title, "", "", "")
    }

    fn title(problem: Option<Problem>) -> Option<String> {
        problem.map(|problem| problem.title)
    }

    /// Begins a start and gives it the child.
    fn start(session: &mut Session<&'static str>, child: &'static str) -> u64 {
        let id = session
            .begin(session.visit())
            .expect("no start is in progress");
        let output = session.spawn(id, || Ok((child, ()))).unwrap();
        assert!(output.is_some());
        id
    }

    fn show(session: &mut Session<&'static str>, child: &'static str) -> u64 {
        let id = start(session, child);
        assert!(matches!(session.ready(id), Ready::Shown(None)));
        id
    }

    #[test]
    fn one_start_at_a_time() {
        let mut session = Session::default();
        let first = start(&mut session, "a");
        assert_eq!(session.begin(session.visit()), None);
        assert!(matches!(session.ready(first), Ready::Shown(None)));
        assert_ne!(session.begin(session.visit()), None);
    }

    #[test]
    fn a_page_that_is_gone_starts_nothing() {
        let mut session = Session::default();
        let visit = session.visit();
        show(&mut session, "a");
        assert_eq!(session.begin(visit), None);
        let visit = session.visit();
        session.leave();
        assert_eq!(session.begin(visit), None);
        assert_ne!(session.begin(session.visit()), None);
    }

    #[test]
    fn switching_during_a_start_hands_out_the_child_and_allows_the_next_start() {
        let mut session = Session::default();
        let first = start(&mut session, "a");
        let dropped = session.leave();
        assert_eq!((dropped.starting, dropped.shown), (Some("a"), None));

        let second = start(&mut session, "b");
        assert!(matches!(session.ready(first), Ready::Dropped));
        assert!(session.take_child(first).is_none());
        assert!(session.failed(first, problem("old")).is_none());
        assert!(
            !session.may_begin(session.visit()),
            "a start is in progress"
        );
        assert!(matches!(session.ready(second), Ready::Shown(None)));
        assert!(session.loaded().is_none());
    }

    #[test]
    fn a_dropped_start_spawns_nothing() {
        let mut session = Session::<&str>::default();
        let id = session.begin(0).unwrap();
        session.leave();
        let output = session.spawn(id, || -> io::Result<(&str, ())> {
            panic!("the start was dropped")
        });
        assert!(output.unwrap().is_none());
    }

    #[test]
    fn a_failure_is_kept_for_the_bundled_page() {
        let mut session = Session::default();
        let id = start(&mut session, "a");
        let failed = session.failed(id, problem("no address")).unwrap();
        assert_eq!((failed.child, failed.reload), (Some("a"), false));
        assert_eq!(title(session.loaded()), Some("no address".to_owned()));
        assert!(session.loaded().is_none());
        assert!(session.may_begin(session.visit()));
    }

    #[test]
    fn a_failure_after_a_reload_loads_the_bundled_page_again() {
        let mut session = Session::default();
        let id = start(&mut session, "a");
        assert!(session.loaded().is_none());
        assert!(session.failed(id, problem("no address")).unwrap().reload);
        assert_eq!(title(session.loaded()), Some("no address".to_owned()));
    }

    #[test]
    fn the_child_can_be_stopped_before_the_start_has_failed() {
        let mut session = Session::default();
        let id = start(&mut session, "a");
        assert_eq!(session.take_child(id), Some("a"));
        assert!(!session.may_begin(session.visit()));
        assert!(
            session
                .failed(id, problem("exited"))
                .unwrap()
                .child
                .is_none()
        );
    }

    #[test]
    fn a_child_that_ended_before_it_was_shown_is_a_failure() {
        let mut session = Session::default();
        let id = start(&mut session, "a");
        assert!(session.exited(id, problem("stopped")).is_none());
        let Ready::Ended(ended) = session.ready(id) else {
            panic!("the child has ended");
        };
        assert_eq!(session.failed(id, ended).unwrap().child, Some("a"));
    }

    #[test]
    fn a_second_child_replaces_the_one_shown() {
        let mut session = Session::default();
        let first = show(&mut session, "a");
        let second = start(&mut session, "b");
        let Ready::Shown(Some(replaced)) = session.ready(second) else {
            panic!("the first child is handed out");
        };
        assert_eq!(replaced, "a");
        assert!(session.exited(first, problem("stopped")).is_none());
        assert_eq!(session.leave().shown, Some("b"));
    }

    #[test]
    fn a_failed_second_start_leaves_the_one_shown() {
        let mut session = Session::default();
        let first = show(&mut session, "a");
        let second = start(&mut session, "b");
        assert!(session.failed(second, problem("no address")).is_some());
        assert_eq!(session.exited(first, problem("stopped")), Some("a"));
    }

    #[test]
    fn the_exit_of_the_child_shown_is_kept_for_the_bundled_page() {
        let mut session = Session::default();
        let id = show(&mut session, "a");
        assert_eq!(session.exited(id, problem("stopped")), Some("a"));
        assert_eq!(title(session.loaded()), Some("stopped".to_owned()));
    }

    #[test]
    fn a_stale_exit_changes_nothing() {
        let mut session = Session::default();
        let first = show(&mut session, "a");
        assert_eq!(session.leave().shown, Some("a"));
        let second = show(&mut session, "b");
        assert!(session.exited(first, problem("stopped")).is_none());
        assert!(session.loaded().is_none());
        assert_eq!(session.exited(second, problem("stopped")), Some("b"));
    }
}
