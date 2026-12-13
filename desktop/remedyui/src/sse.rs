//! Server-sent event frames from remedy-runtime (`event:` plus JSON `data:`).

/// One frame from `/messages/stream` or `stream/attach`.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Frame {
    /// The SSE `event:` name, if the server sent one.
    pub event: String,
    /// Payload `type` when the data is JSON, else the event name.
    pub kind: String,
    /// Raw data string (JSON or plain).
    pub data: String,
}

/// Incremental SSE parser: push chunks, pull complete frames.
#[derive(Default)]
pub struct Parser {
    buf: String,
    event: String,
    data: String,
    /// Bytes after the last newline of the network reads so far: a read can
    /// end inside a multi-byte character, so they wait for the rest.
    pending: Vec<u8>,
}

impl Parser {
    /// An empty parser.
    pub fn new() -> Self {
        Self::default()
    }

    /// Consumes raw bytes from the network. Only whole lines are decoded (a
    /// newline is never inside a UTF-8 character), so a character split
    /// across two reads arrives intact instead of as U+FFFD.
    pub fn push_bytes(&mut self, chunk: &[u8]) -> Vec<Frame> {
        self.pending.extend_from_slice(chunk);
        let Some(end) = self.pending.iter().rposition(|&b| b == b'\n') else {
            return Vec::new();
        };
        let lines: Vec<u8> = self.pending.drain(..=end).collect();
        self.push(&String::from_utf8_lossy(&lines))
    }

    /// Consumes `chunk` and returns every complete frame in order.
    pub fn push(&mut self, chunk: &str) -> Vec<Frame> {
        // The lines are read in place and the buffer is shortened once, so a
        // long replay arriving in one read costs its length, not its length
        // times its lines.
        let mut buf = std::mem::take(&mut self.buf);
        buf.push_str(chunk);
        let mut out = Vec::new();
        let mut start = 0;
        while let Some(nl) = buf[start..].find('\n') {
            let raw = &buf[start..start + nl];
            start += nl + 1;
            self.line(raw.strip_suffix('\r').unwrap_or(raw), &mut out);
        }
        buf.drain(..start);
        self.buf = buf;
        out
    }

    fn line(&mut self, line: &str, out: &mut Vec<Frame>) {
        if line.is_empty() {
            if !self.data.is_empty() || !self.event.is_empty() {
                out.push(self.take_frame());
            }
            return;
        }
        if line.starts_with(':') {
            return;
        }
        if let Some(v) = line.strip_prefix("event:") {
            self.event = v.trim().to_string();
        } else if let Some(v) = line.strip_prefix("data:") {
            let v = v.strip_prefix(' ').unwrap_or(v);
            if !self.data.is_empty() {
                self.data.push('\n');
            }
            self.data.push_str(v);
        }
    }

    fn take_frame(&mut self) -> Frame {
        let data = std::mem::take(&mut self.data);
        let event = std::mem::take(&mut self.event);
        let kind = json_type(&data).unwrap_or_else(|| event.clone());
        Frame { event, kind, data }
    }
}

/// The payload's `type`, read without building the rest of it: every token of
/// a reply passes through here.
fn json_type(data: &str) -> Option<String> {
    #[derive(serde::Deserialize)]
    struct Typed<'a> {
        #[serde(rename = "type", borrow, default)]
        kind: Option<std::borrow::Cow<'a, str>>,
    }
    let typed: Typed = serde_json::from_str(data).ok()?;
    typed.kind.map(|k| k.into_owned())
}

/// Text carried by a `token` (or `text`) frame.
pub fn token_text(data: &str) -> String {
    let Ok(v) = serde_json::from_str::<serde_json::Value>(data) else {
        return data.to_string();
    };
    v.get("text")
        .or_else(|| v.get("delta"))
        .or_else(|| v.get("content"))
        .and_then(|t| t.as_str())
        .unwrap_or("")
        .to_string()
}

/// Error message from an `error` frame, if any.
pub fn error_text(data: &str) -> String {
    let Ok(v) = serde_json::from_str::<serde_json::Value>(data) else {
        return data.to_string();
    };
    v.get("message")
        .or_else(|| v.get("error"))
        .or_else(|| v.get("detail"))
        .and_then(|t| t.as_str())
        .unwrap_or("the mind hit an error")
        .to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_a_character_split_across_reads() {
        let frame = "data: {\"type\":\"token\",\"text\":\"Grüße 日本\"}\n\n".as_bytes();
        let mut p = Parser::new();
        let mut frames = Vec::new();
        // Cut inside "ü" and inside "日".
        let cut1 = frame.iter().position(|&b| b == 0xC3).unwrap() + 1;
        let cut2 = frame.iter().position(|&b| b == 0xE6).unwrap() + 2;
        frames.extend(p.push_bytes(&frame[..cut1]));
        frames.extend(p.push_bytes(&frame[cut1..cut2]));
        frames.extend(p.push_bytes(&frame[cut2..]));
        assert_eq!(frames.len(), 1);
        assert!(frames[0].data.contains("Grüße 日本"), "{}", frames[0].data);
    }

    #[test]
    fn splits_event_and_type() {
        let mut p = Parser::new();
        let frames = p.push("event: token\ndata: {\"type\":\"token\",\"text\":\"Hi\"}\n\n");
        assert_eq!(frames.len(), 1);
        assert_eq!(frames[0].kind, "token");
        assert_eq!(token_text(&frames[0].data), "Hi");
    }

    #[test]
    fn accepts_partial_chunks_and_type_only_payloads() {
        let mut p = Parser::new();
        assert!(p.push("data: {\"type\":").is_empty());
        let frames = p.push("\"done\"}\n\n");
        assert_eq!(frames.len(), 1);
        assert_eq!(frames[0].kind, "done");
    }

    #[test]
    fn many_frames_in_one_read_come_out_in_order() {
        let mut p = Parser::new();
        let mut chunk = String::new();
        for i in 0..2000 {
            chunk.push_str(&format!("event: token\r\ndata: {{\"type\":\"token\",\"text\":\"{i}\"}}\r\n\r\n"));
        }
        chunk.push_str("data: {\"type\":\"do");
        let frames = p.push(&chunk);
        assert_eq!(frames.len(), 2000);
        assert_eq!(token_text(&frames[1999].data), "1999");
        let rest = p.push("ne\"}\n\n");
        assert_eq!(rest.len(), 1);
        assert_eq!(rest[0].kind, "done");
    }

    #[test]
    fn kind_falls_back_to_the_event_name() {
        let mut p = Parser::new();
        let frames = p.push("event: ping\ndata: {\"type\":3}\n\nevent: note\ndata: plain words\n\ndata: {\"type\":\"a\\u0062\"}\n\n");
        assert_eq!(frames.iter().map(|f| f.kind.as_str()).collect::<Vec<_>>(), ["ping", "note", "ab"]);
    }

    #[test]
    fn session_events_hello_and_created() {
        let mut p = Parser::new();
        let chunk = "event: hello\ndata: {\"type\":\"hello\"}\n\nevent: session_created\ndata: {\"type\":\"session_created\",\"session_id\":\"s1\"}\n\n";
        let frames = p.push(chunk);
        assert_eq!(frames.len(), 2);
        assert_eq!(frames[0].kind, "hello");
        assert_eq!(frames[1].kind, "session_created");
        assert_eq!(frames[1].event, "session_created");
    }
}
