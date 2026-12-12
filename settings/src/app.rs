use crate::helper::{self, Done};
use crate::page::{Action, Page, Qr, Row};
use rayui::prelude::*;
use std::collections::{BTreeMap, BTreeSet, VecDeque};
use std::path::PathBuf;
use std::sync::mpsc::{Receiver, TryRecvError};

#[derive(Clone)]
pub enum Msg {
    Activate(String),
    Close,
    Confirm,
    Edit(KeyboardMsg),
    Mask,
    ReplacePassword,
    ClearPassword,
    Back,
}

enum Overlay {
    Confirm {
        action: Action,
        label: String,
        question: String,
        danger: bool,
    },
    Edit {
        id: String,
        keyboard: Keyboard,
        secret: bool,
        numeric: bool,
        error: Option<String>,
    },
    Password {
        configured: bool,
    },
}

pub struct Settings {
    helper: PathBuf,
    page: Option<Result<Page, String>>,
    work: Option<Receiver<Done>>,
    asked: f64,
    pending: BTreeMap<String, String>,
    working: BTreeSet<String>,
    queued: VecDeque<Action>,
    overlay: Option<Overlay>,
    error: Option<(String, f64)>,
    feedback: Option<String>,
    advanced: bool,
}

fn tr(en: &'static str, zh: &'static str) -> &'static str {
    if Strings::current() == Strings::ZH {
        zh
    } else {
        en
    }
}

/// Pre-seed Chinese labels to keep the first settings frame smooth.
const SEED_ZH: &[&str] = &[
    // settings/src/app.rs
    "无法读取设置",
    "正在读取设置",
    "Fn  退出",
    "显示",
    "隐藏",
    "失败：",
    "未连接",
    "服务已停止",
    "尚未设置 MQTT 地址",
    "配置 MQTT",
    "填写 MQTT 地址，以及 broker 要求的账号和密码。",
    "连接",
    "已连接",
    "请检查 MQTT TLS 设置",
    "连接失败，正在重试",
    "已断开，正在重连",
    "应用状态",
    "通过 MQTT 上报当前应用和用户档案。",
    "MQTT 地址",
    "用户名",
    "密码（输入以替换）",
    "设备 ID",
    "设备名称",
    "HA 自动发现",
    "HA 发现前缀",
    "状态主题前缀",
    "CA 证书路径（可选）",
    "启动服务",
    "状态主题",
    "MQTT 主机",
    "端口",
    "密码",
    "已设置",
    "未设置",
    "高级设置",
    "返回",
    "保存中",
    "已保存",
    "取消",
    "替换密码",
    "清除密码",
    "确认清除密码？",
    "清除后将不再发送密码。",
    "保留当前密码",
    "测试连接",
    "连接测试中",
    "连接测试成功",
    "完整 MQTT 地址",
    "请先设置主机",
    "Home Assistant 自动发现",
    "Home Assistant 需连接同一 MQTT 服务器。",
    "关闭后将移除该设备已发现的 Home Assistant 实体。是否继续？",
];

fn seed_text_for(strings: Strings) -> Vec<String> {
    if strings == Strings::ZH {
        SEED_ZH.iter().map(|&s| s.to_owned()).collect()
    } else {
        Vec::new()
    }
}

impl Settings {
    pub fn new(helper: PathBuf) -> Self {
        Self {
            helper,
            page: None,
            work: None,
            asked: f64::NEG_INFINITY,
            pending: BTreeMap::new(),
            working: BTreeSet::new(),
            queued: VecDeque::new(),
            overlay: None,
            error: None,
            feedback: None,
            advanced: false,
        }
    }

    fn send(&mut self, action: Option<Action>, now: f64) {
        self.asked = now;
        self.work = Some(helper::start(self.helper.clone(), action));
    }

    fn act(&mut self, action: Action, toggle: bool, now: f64) {
        self.error = None;
        self.feedback = None;
        if let Action::Set(id, value) = &action {
            if toggle {
                self.pending.insert(id.clone(), value.clone());
            }
            self.queued
                .retain(|other| !matches!(other, Action::Set(key, _) if key == id));
        }
        if !toggle {
            self.working.insert(action.id().to_owned());
        }
        if self.work.is_some() {
            self.queued.push_back(action);
        } else {
            self.send(Some(action), now);
        }
    }

    fn activate(&mut self, id: String, now: f64) {
        if id == "advanced" {
            self.advanced = true;
            return;
        }
        if self.working.contains(&id) {
            return;
        }
        let Some(Ok(page)) = &self.page else { return };
        if id == "password" {
            self.overlay = Some(Overlay::Password {
                configured: page.password_set,
            });
            return;
        }
        match page.rows.iter().find(|row| row.id() == Some(&id)) {
            Some(Row::Toggle { value, .. }) => {
                let on = self.pending.get(&id).map_or(*value, |v| v == "true");
                if id == "ha_auto_discovery" && on {
                    self.overlay = Some(Overlay::Confirm {
                        action: Action::Set(id, "false".into()),
                        label: tr("Disable discovery", "关闭自动发现").into(),
                        question: tr("This removes this device's discovered Home Assistant entities. Continue?",
                            "关闭后将移除该设备已发现的 Home Assistant 实体。是否继续？").into(),
                        danger: true,
                    });
                    return;
                }
                self.act(Action::Set(id, (!on).to_string()), true, now);
            }
            Some(Row::Button {
                label,
                danger,
                confirm: Some(question),
                ..
            }) => {
                self.overlay = Some(Overlay::Confirm {
                    action: Action::Press(id),
                    question: question.clone(),
                    label: label.clone(),
                    danger: *danger,
                });
            }
            Some(Row::Button { .. }) => self.act(Action::Press(id), false, now),
            Some(Row::Text {
                label,
                value,
                secret,
                max,
                ..
            }) => {
                let keyboard = Keyboard::new(label, value).masked(*secret).max_len(*max);
                let numeric = id == "broker_port";
                self.overlay = Some(Overlay::Edit {
                    id,
                    keyboard,
                    secret: *secret,
                    numeric,
                    error: None,
                });
            }
            _ => {}
        }
    }

    fn item(&self, item: &Row) -> Element<Msg> {
        let label = item.label();
        let entry = match item {
            Row::Section { .. } => section(label),
            Row::Busy { .. } => list_row(label).trailing(Trailing::Spinner),
            Row::Notice { body, .. } => {
                let mut lines = vec![text(label).style(Type::BodyStrong).fill_width().wrap()];
                if !body.is_empty() {
                    lines.push(text(body).role(Role::OnSurfaceVariant).wrap().fill_width());
                }
                surface(lines).pad(16.0).gap(6.0).fill_width()
            }
            Row::Info { value, .. } => list_row(label).detail(value),
            Row::Link { url, qr, .. } => {
                let qr = qr.clone();
                let image = custom(move |p, bounds, _| draw_qr(p, bounds, &qr))
                    .size(Size::Fixed(248.0), Size::Fixed(248.0));
                row([
                    image,
                    column([
                        text(label).style(Type::BodyStrong).wrap().fill_width(),
                        text(url)
                            .style(Type::Label)
                            .role(Role::OnSurfaceVariant)
                            .wrap()
                            .fill_width(),
                    ])
                    .gap(12.0)
                    .fill_width(),
                ])
                .gap(24.0)
                .align(Align::Center)
                .pad(12.0)
                .fill_width()
            }
            Row::Toggle { id, value, .. } => {
                let on = self.pending.get(id).map_or(*value, |v| v == "true");
                list_row(label).trailing(Trailing::Switch(on))
            }
            Row::Button { danger, .. } => list_row(label)
                .role(if *danger { Role::Error } else { Role::Primary })
                .trailing(Trailing::Chevron),
            Row::Text { value, secret, .. } => {
                let entry = list_row(label).trailing(Trailing::Chevron);
                if item.id() == Some("password") {
                    let configured = self
                        .page
                        .as_ref()
                        .and_then(|p| p.as_ref().ok())
                        .is_some_and(|p| p.password_set);
                    entry.detail(if configured {
                        tr("Set", "已设置")
                    } else {
                        tr("Not set", "未设置")
                    })
                } else if value.is_empty() {
                    entry
                } else {
                    entry.detail(if *secret {
                        "••••••••"
                    } else {
                        value
                    })
                }
            }
        };
        if let Some(id) = item.id() {
            let has_host = self.page.as_ref().and_then(|p| p.as_ref().ok()).is_some_and(|p|
                p.rows.iter().any(|row| matches!(row, Row::Text { id, value, .. } if id == "broker_host" && !value.is_empty())));
            let entry = if self.working.contains(id) {
                entry.trailing(Trailing::Spinner)
            } else {
                entry
            };
            entry
                .on_press(Msg::Activate(id.into()))
                .disabled(!has_host && matches!(id, "broker_port" | "broker_tls" | "test"))
                .height(Size::Fixed(44.0))
                .key(("control", id))
        } else if item.focusable() {
            entry.focusable().key(("value", label))
        } else {
            entry.key(("heading", label))
        }
    }

    fn visible_rows<'a>(&self, data: &'a Page) -> Vec<&'a Row> {
        let ids: &[&str] = if self.advanced {
            &[
                "device_id",
                "topic_prefix",
                "discovery_prefix",
                "ca_file",
                "broker",
            ]
        } else {
            &[
                "broker_host",
                "broker_port",
                "broker_tls",
                "username",
                "password",
                "device_name",
                "ha_auto_discovery",
                "test",
                "start",
            ]
        };
        ids.iter()
            .filter_map(|id| data.rows.iter().find(|row| row.id() == Some(*id)))
            .collect()
    }

    fn complete(&mut self, done: Done, now: f64) {
        self.work = None;
        if self.queued.is_empty() {
            self.pending.clear();
            self.working.clear();
        }
        if let Some(error) = done.failed {
            let message = format!("{}{}", tr("Failed: ", "失败："), localized_error(&error));
            if let Some(Overlay::Edit { id, error, .. }) = &mut self.overlay {
                if done.action.as_ref().is_some_and(|a| a.id() == id) {
                    *error = Some(message.clone());
                }
            }
            self.error = Some((message, now));
        } else if let Some(action) = done.action {
            if matches!(&self.overlay, Some(Overlay::Edit { id, .. }) if action.id() == id) {
                self.overlay = None;
            }
            self.feedback = Some(
                if action.id() == "test" {
                    tr("Connection test passed", "连接测试成功")
                } else {
                    tr("Saved", "已保存")
                }
                .into(),
            );
            self.error = None;
        }
        self.page = Some(done.page);
    }
}

fn localized_error(error: &str) -> String {
    if Strings::current() != Strings::ZH {
        return error.into();
    }
    match error {
        "broker port must be between 1 and 65535" => "端口必须在 1–65535 之间",
        "enter a hostname or IP address without a protocol or port" => {
            "请输入主机名或 IP 地址，不含协议和端口"
        }
        "set the MQTT host first" => "请先设置 MQTT 主机",
        "enter a password, or choose Clear password" => "请输入密码；如需清除，请选择“清除密码”",
        "connection not established; check host, TLS and credentials"
        | "connection failed; check host, TLS and credentials" => {
            "连接失败，请检查主机、TLS、用户名和密码"
        }
        "connection test timed out" => "连接测试超时，请检查网络",
        _ => error,
    }
    .into()
}

impl App for Settings {
    type Msg = Msg;

    fn title(&self) -> String {
        "Gizlet MQTT".into()
    }
    fn sounds(&self) -> bool {
        false
    }
    fn seed_text(&self) -> Vec<String> {
        seed_text_for(Strings::current())
    }

    fn view(&self) -> Element<Msg> {
        let items = match &self.page {
            Some(Ok(data)) => {
                let mut items: Vec<Element<Msg>> = self
                    .visible_rows(data)
                    .into_iter()
                    .map(|item| self.item(item))
                    .collect();
                if self.advanced {
                    if let Some(item) = data.rows.last().filter(|r| matches!(r, Row::Info { .. })) {
                        items.push(self.item(item));
                    }
                } else {
                    items.push(
                        list_row(tr("Advanced settings", "高级设置"))
                            .trailing(Trailing::Chevron)
                            .on_press(Msg::Activate("advanced".into()))
                            .height(Size::Fixed(44.0))
                            .key("advanced"),
                    );
                }
                items
            }
            Some(Err(error)) => vec![self.item(&Row::Notice {
                label: tr("Can't read the settings", "无法读取设置").into(),
                body: error.clone(),
            })],
            None => {
                vec![list_row(tr("Reading the settings", "正在读取设置"))
                    .trailing(Trailing::Spinner)]
            }
        };
        let connection = self
            .page
            .as_ref()
            .and_then(|p| p.as_ref().ok())
            .and_then(|p| p.rows.first())
            .and_then(|row| {
                if let Row::Info { value, .. } = row {
                    Some(value.as_str())
                } else {
                    None
                }
            })
            .unwrap_or(tr("Reading the settings", "正在读取设置"));
        let feedback = if self.working.contains("test") {
            tr("Testing connection", "连接测试中")
        } else if !self.working.is_empty() || !self.pending.is_empty() {
            tr("Saving", "保存中")
        } else {
            self.feedback.as_deref().unwrap_or("")
        };
        let mut content = vec![row([
            text(connection).style(Type::Label).fill_width(),
            text(feedback).style(Type::Caption).role(Role::Primary),
        ])
        .fill_width()];
        if let Some((error, _)) = &self.error {
            content.push(
                text(error)
                    .role(Role::Error)
                    .style(Type::Caption)
                    .wrap()
                    .fill_width(),
            );
        }
        content.extend([
            column(items)
                .gap(2.0)
                .pad(4.0)
                .fill()
                .scroll()
                .key(if self.advanced {
                    "advanced-page"
                } else {
                    "basic-page"
                }),
            text(if self.advanced {
                tr("B  Back  ·  Fn  Exit", "B  返回  ·  Fn  退出")
            } else {
                tr(
                    "Fields save automatically · Fn Exit",
                    "逐项自动保存 · Fn 退出",
                )
            })
            .style(Type::Caption)
            .role(Role::OnSurfaceVariant),
        ]);
        if !self.advanced {
            content.push(
                text(tr(
                    "Home Assistant must use the same MQTT broker.",
                    "Home Assistant 需连接同一 MQTT 服务器。",
                ))
                .style(Type::Caption)
                .role(Role::OnSurfaceVariant),
            );
        }
        let body = column(content).gap(6.0).fill();
        let overlay = match &self.overlay {
            Some(Overlay::Confirm {
                label,
                question,
                danger,
                ..
            }) => {
                let prompt = dialog(label, question)
                    .action(Strings::current().cancel, Msg::Close)
                    .on_back(Msg::Close);
                let prompt = if *danger {
                    prompt.danger(label, Msg::Confirm)
                } else {
                    prompt.action(label, Msg::Confirm)
                };
                Some(prompt.into())
            }
            Some(Overlay::Edit {
                id,
                keyboard,
                secret,
                numeric,
                error,
                ..
            }) => {
                let mut keyboard = keyboard.clone();
                if *secret {
                    let hint = if keyboard.masked {
                        tr("Show", "显示")
                    } else {
                        tr("Hide", "隐藏")
                    };
                    keyboard.title = format!("{}   ·   X {hint}", keyboard.title);
                    Some(edit_keyboard(
                        &keyboard,
                        Some(hint),
                        *numeric,
                        error.as_deref(),
                        self.working.contains(id),
                    ))
                } else {
                    Some(edit_keyboard(
                        &keyboard,
                        None,
                        *numeric,
                        error.as_deref(),
                        self.working.contains(id),
                    ))
                }
            }
            Some(Overlay::Password { configured }) => {
                let prompt = dialog(
                    tr("Password", "密码"),
                    if *configured {
                        tr(
                            "The saved password is kept unless you replace or clear it.",
                            "当前密码已保存。可以替换或清除，也可以取消保留。",
                        )
                    } else {
                        tr("No password is configured.", "尚未设置密码。")
                    },
                )
                .action(Strings::current().cancel, Msg::Close)
                .action(tr("Replace password", "替换密码"), Msg::ReplacePassword)
                .on_back(Msg::Close);
                Some(
                    if *configured {
                        prompt.danger(tr("Clear password", "清除密码"), Msg::ClearPassword)
                    } else {
                        prompt
                    }
                    .into(),
                )
            }
            None => None,
        };
        page(if self.advanced {
            tr("Advanced settings", "高级设置")
        } else {
            "Gizlet MQTT"
        })
        .body(body)
        .overlay(overlay)
        .on_back(Msg::Back)
        .into()
    }

    fn update(&mut self, msg: Msg, cx: &mut Cx) {
        match msg {
            Msg::Activate(id) => self.activate(id, cx.now),
            Msg::Close => {
                if !matches!(&self.overlay, Some(Overlay::Edit { id, .. }) if self.working.contains(id))
                {
                    self.overlay = None;
                }
            }
            Msg::Back => {
                if self.advanced {
                    self.advanced = false;
                } else {
                    cx.quit();
                }
            }
            Msg::ReplacePassword => {
                self.overlay = Some(Overlay::Edit {
                    id: "password".into(),
                    keyboard: Keyboard::new(tr("Replace password", "替换密码"), "")
                        .masked(true)
                        .max_len(512),
                    secret: true,
                    numeric: false,
                    error: None,
                });
            }
            Msg::ClearPassword => {
                self.overlay = Some(Overlay::Confirm {
                    action: Action::Press("clear_password".into()),
                    label: tr("Clear password", "清除密码").into(),
                    question: tr(
                        "Clear the saved password?",
                        "清除后将不再发送密码。确认清除密码？",
                    )
                    .into(),
                    danger: true,
                });
            }
            Msg::Confirm => {
                if let Some(Overlay::Confirm { action, .. }) = self.overlay.take() {
                    let toggle = matches!(&action, Action::Set(_, value) if value == "false");
                    self.act(action, toggle, cx.now);
                }
            }
            Msg::Mask => {
                if let Some(Overlay::Edit {
                    keyboard,
                    secret: true,
                    ..
                }) = &mut self.overlay
                {
                    keyboard.masked = !keyboard.masked;
                }
            }
            Msg::Edit(key) => {
                if let Some(Overlay::Edit {
                    id,
                    keyboard,
                    error,
                    numeric,
                    ..
                }) = &mut self.overlay
                {
                    if self.working.contains(id) {
                        return;
                    }
                    if *numeric {
                        let invalid = match &key {
                            KeyboardMsg::Key(rayui::keyboard::Key::Char(c))
                            | KeyboardMsg::Text(rayui::platform::input::TextInput::Char(c)) => {
                                !c.is_ascii_digit()
                            }
                            KeyboardMsg::Key(rayui::keyboard::Key::Space) => true,
                            _ => false,
                        };
                        if invalid {
                            return;
                        }
                    }
                    *error = None;
                    if let Some(event) = keyboard.update(key) {
                        let id = id.clone();
                        if let KeyboardEvent::Submit(value) = event {
                            self.act(Action::Set(id, value), false, cx.now);
                        } else {
                            self.overlay = None;
                        }
                    }
                }
            }
        }
    }

    fn tick(&mut self, cx: &mut Cx) -> bool {
        let mut changed = false;
        let done = self.work.as_ref().and_then(|work| match work.try_recv() {
            Ok(done) => Some(done),
            Err(TryRecvError::Disconnected) => Some(Done {
                action: None,
                failed: None,
                page: Err("the helper stopped".into()),
            }),
            Err(TryRecvError::Empty) => None,
        });
        if let Some(done) = done {
            self.complete(done, cx.now);
            changed = true;
        }
        if self.work.is_none() {
            if let Some(action) = self.queued.pop_front() {
                self.send(Some(action), cx.now);
            } else {
                let refresh = match &self.page {
                    Some(Ok(data)) => data.refresh,
                    _ => 3.0,
                };
                if cx.now - self.asked >= refresh {
                    self.send(None, cx.now);
                }
            }
        }
        changed
    }
}

fn keyboard_rows(keyboard: &Keyboard, numeric: bool) -> Vec<Vec<rayui::keyboard::Key>> {
    use rayui::keyboard::Key;
    if numeric {
        vec![
            vec![Key::Char('1'), Key::Char('2'), Key::Char('3')],
            vec![Key::Char('4'), Key::Char('5'), Key::Char('6')],
            vec![Key::Char('7'), Key::Char('8'), Key::Char('9')],
            vec![Key::Backspace, Key::Char('0'), Key::Done],
        ]
    } else {
        keyboard.rows()
    }
}

fn edit_keyboard(
    keyboard: &Keyboard,
    hint: Option<&str>,
    numeric: bool,
    error: Option<&str>,
    saving: bool,
) -> Element<Msg> {
    use rayui::element::{KeyFace, Widget};
    use rayui::keyboard::Key;
    let strings = Strings::current();
    let mut contents = vec![
        row([
            text(&keyboard.title).style(Type::Title).fill_width(),
            button(strings.cancel).on_press(Msg::Close).disabled(saving),
        ])
        .fill_width(),
        field(&keyboard.text, "")
            .masked(keyboard.masked)
            .cursor(true),
    ];
    if let Some(error) = error {
        contents.push(
            text(error)
                .style(Type::Caption)
                .role(Role::Error)
                .wrap()
                .fill_width(),
        );
    }
    if saving {
        contents.push(text(tr("Saving", "保存中")).role(Role::Primary));
    }
    let rows = keyboard_rows(keyboard, numeric);
    for (row_index, keys) in rows.into_iter().enumerate() {
        let mut cells = Vec::new();
        for (col_index, key) in keys.into_iter().enumerate() {
            let face = match key {
                Key::Char(ch) => KeyFace::Text(ch.to_string()),
                Key::Backspace => KeyFace::Icon(Icon::Backspace),
                Key::Shift => KeyFace::Icon(if keyboard.shift {
                    Icon::ShiftOn
                } else {
                    Icon::Shift
                }),
                Key::Symbols => KeyFace::Text(if keyboard.symbols { "ABC" } else { "#+=" }.into()),
                Key::Space => KeyFace::Text(strings.space.into()),
                Key::Done => KeyFace::Text(strings.done.into()),
            };
            let mut cell = Element::new(Widget::Key {
                face,
                accent: key == Key::Done,
                active: key == Key::Shift && keyboard.shift,
            })
            .width(Size::Fill(key.width()))
            .on_press(Msg::Edit(KeyboardMsg::Key(key)))
            .disabled(saving)
            .key((row_index, col_index));
            if let Some(hint) = hint {
                cell = cell.on_secondary(Msg::Mask, hint);
            }
            cells.push(if row_index == usize::from(!numeric) && col_index == 0 {
                cell.autofocus()
            } else {
                cell
            });
        }
        contents.push(row(cells).gap(8.0).fill_width());
    }
    let sheet = surface(contents).gap(12.0).pad(32.0).fill_width();
    stack([
        Element::new(Widget::Scrim).fill(),
        column([sheet]).fill().justify(Justify::End),
    ])
    .fill()
    .modal()
    .appear()
    .on_text(|input| Msg::Edit(KeyboardMsg::Text(input)))
    .on_back_hint(Msg::Edit(KeyboardMsg::Back), strings.delete)
    .on_tertiary(Msg::Edit(KeyboardMsg::Key(Key::Space)), strings.space)
    .on_menu(Msg::Edit(KeyboardMsg::Key(Key::Done)), strings.done)
}

fn draw_qr(painter: &Painter, bounds: Rect, qr: &Qr) {
    let scale = painter.scale;
    let side = bounds.w.min(bounds.h);
    let module = (side * scale / (qr.width + 8) as f32).floor() / scale;
    let snap = |value: f32| (value * scale).round() / scale;
    let left = snap(bounds.cx() - module * qr.width as f32 / 2.0);
    let top = snap(bounds.cy() - module * qr.width as f32 / 2.0);
    painter.rect(bounds.x, bounds.y, bounds.w, bounds.h, 0.0, rgb(0xffffff));
    for row in 0..qr.width {
        let y = top + row as f32 * module;
        let mut col = 0;
        while col < qr.width {
            if !qr.at(col, row) {
                col += 1;
                continue;
            }
            let start = col;
            while col < qr.width && qr.at(col, row) {
                col += 1;
            }
            painter.rect(
                left + start as f32 * module,
                y,
                (col - start) as f32 * module,
                module,
                0.0,
                rgb(0),
            );
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn test_page() -> Page {
        Page::parse(
            r#"{"password_set":true,"rows":[
            {"type":"info","label":"Connection","value":"Connected"},
            {"type":"text","id":"broker_host","label":"Host","value":"example.invalid"},
            {"type":"text","id":"broker_port","label":"Port","value":"1883"},
            {"type":"text","id":"password","label":"Password","secret":true},
            {"type":"text","id":"device_id","label":"Device ID","value":"demo"},
            {"type":"toggle","id":"ha_auto_discovery","label":"Discovery","value":true}
        ]}"#,
        )
        .unwrap()
    }

    #[test]
    fn groups_settings_and_keeps_password_private() {
        let mut settings = Settings::new("unused".into());
        let page = test_page();
        assert!(page.password_set);
        let ids: Vec<_> = settings
            .visible_rows(&page)
            .into_iter()
            .filter_map(Row::id)
            .collect();
        assert!(ids.contains(&"broker_host") && !ids.contains(&"device_id"));
        settings.advanced = true;
        assert_eq!(
            settings
                .visible_rows(&page)
                .iter()
                .filter_map(|r| r.id())
                .collect::<Vec<_>>(),
            vec!["device_id"]
        );
        settings.page = Some(Ok(page));
        settings.activate("password".into(), 0.0);
        assert!(matches!(
            settings.overlay,
            Some(Overlay::Password { configured: true })
        ));
        settings.overlay = None;
        settings.activate("ha_auto_discovery".into(), 0.0);
        assert!(
            matches!(settings.overlay, Some(Overlay::Confirm { action: Action::Set(ref id, ref value), .. })
            if id == "ha_auto_discovery" && value == "false")
        );
        assert!(settings.work.is_none(), "confirmation must precede saving");
    }

    #[test]
    fn failed_save_preserves_editor_and_error_across_refresh() {
        let mut settings = Settings::new("unused".into());
        settings.overlay = Some(Overlay::Edit {
            id: "broker_port".into(),
            keyboard: Keyboard::new("Port", "65536"),
            secret: false,
            numeric: true,
            error: None,
        });
        settings.working.insert("broker_port".into());
        settings.complete(
            Done {
                action: Some(Action::Set("broker_port".into(), "65536".into())),
                failed: Some("broker port must be between 1 and 65535".into()),
                page: Ok(test_page()),
            },
            1.0,
        );
        assert!(
            matches!(&settings.overlay, Some(Overlay::Edit { keyboard, error: Some(_), .. }) if keyboard.text == "65536")
        );
        assert!(settings.working.is_empty());
        settings.complete(
            Done {
                action: None,
                failed: None,
                page: Ok(test_page()),
            },
            10.0,
        );
        assert!(
            settings.error.is_some(),
            "refresh must not hide an unresolved error"
        );
        settings.complete(
            Done {
                action: Some(Action::Set("broker_port".into(), "1883".into())),
                failed: None,
                page: Ok(test_page()),
            },
            11.0,
        );
        assert!(
            settings.overlay.is_none() && settings.error.is_none() && settings.feedback.is_some()
        );
    }

    #[test]
    fn numeric_editor_has_only_digits_and_fits_the_screen() {
        use rayui::geom::Rect;
        use rayui::layout::{layout, LayoutCx};
        struct Metrics;
        impl rayui::paint::Measure for Metrics {
            fn text_width(&mut self, text: &str, size: f32, _: Weight) -> f32 {
                text.chars()
                    .map(|c| if c.is_ascii() { size * 0.6 } else { size })
                    .sum()
            }
        }
        let mut settings = Settings::new("unused".into());
        settings.page = Some(Ok(test_page()));
        settings.overlay = Some(Overlay::Edit {
            id: "broker_port".into(),
            keyboard: Keyboard::new("Port", "0"),
            secret: false,
            numeric: true,
            error: Some("Port must be between 1 and 65535".into()),
        });
        let view = settings.view();
        let theme = Theme::default();
        let mut metrics = Metrics;
        let layout = layout(
            &view,
            Rect::new(0.0, 0.0, 960.0, 720.0),
            &mut LayoutCx {
                theme: &theme,
                measure: &mut metrics,
                offset: &|_| 0.0,
            },
        );
        let mut modal_nodes = 0;
        for node in &layout.nodes {
            if node.layer > 0 {
                modal_nodes += 1;
                assert!(
                    node.rect.y >= 0.0 && node.rect.bottom() <= 720.1 && node.rect.w >= 0.0,
                    "editor is outside the viewport"
                );
            }
        }
        assert!(modal_nodes > 0);
        let mut digits = BTreeSet::new();
        for key in keyboard_rows(&Keyboard::new("Port", ""), true)
            .into_iter()
            .flatten()
        {
            if let rayui::keyboard::Key::Char(c) = key {
                assert!(c.is_ascii_digit());
                digits.insert(c);
            }
        }
        assert_eq!(digits.len(), 10);
    }

    #[test]
    fn seeds_chinese_strings_only_for_zh() {
        assert!(seed_text_for(Strings::EN).is_empty());
        let zh: String = seed_text_for(Strings::ZH).concat();
        for required in [
            "无法读取设置",
            "正在读取设置",
            "退出",
            "显示",
            "隐藏",
            "失败：",
            "密码（输入以替换）",
            "尚未设置 MQTT 地址",
            "启动服务",
        ] {
            for ch in required.chars().filter(|c| !c.is_ascii()) {
                assert!(
                    zh.contains(ch),
                    "missing seeded char {ch:?} from {required:?}"
                );
            }
        }
    }
}
