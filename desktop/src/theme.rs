//! Cores, letras e pecas de desenho do Open-LLMs, da identidade visual do
//! Open World (Open-Build, brand/tokens.json). Nada de cor inventada aqui.
use eframe::egui::{
    self, Color32, CornerRadius, FontFamily, FontId, Pos2, Rect, Sense, Stroke, Vec2,
};

#[derive(Clone, Copy)]
pub struct Palette {
    pub dark: bool,
    /// Fundo da janela (barra de titulo e menu lateral): `bg`.
    pub window: Color32,
    /// Area de trabalho: `bg2` no escuro, `surface` no claro.
    pub panel: Color32,
    pub panel_border: Color32,
    /// Caixa de mensagem, balao do usuario, listas: `surface`.
    pub raised: Color32,
    pub chip: Color32,
    pub hover: Color32,
    pub active: Color32,
    pub text: Color32,
    pub text_strong: Color32,
    pub muted: Color32,
    pub text3: Color32,
    pub faint: Color32,
    pub border_strong: Color32,
    pub input: Color32,
    /// Botao principal (#1864dc) e o azul da marca.
    pub accent: Color32,
    pub accent_text: Color32,
    pub primary: Color32,
    pub primary_ink: Color32,
    pub primary_subtle: Color32,
    pub danger: Color32,
    pub danger_ink: Color32,
    pub danger_subtle: Color32,
    pub ok: Color32,
    pub ok_ink: Color32,
    pub ok_subtle: Color32,
    pub warn_ink: Color32,
    pub warn_subtle: Color32,
    pub high: Color32,
    pub code_bg: Color32,
}

const fn hex(c: u32) -> Color32 {
    Color32::from_rgb((c >> 16) as u8, (c >> 8) as u8, c as u8)
}

/// Degrade da logo: de cima a esquerda (#38c8ff) para baixo a direita (#1d4ed8).
pub const GRAD_A: Color32 = hex(0x38c8ff);
pub const GRAD_B: Color32 = hex(0x1d4ed8);
pub const ACTION: Color32 = hex(0x1864dc);

pub fn palette(dark: bool) -> Palette {
    if dark {
        Palette {
            dark,
            window: hex(0x101214),
            panel: hex(0x16181d),
            panel_border: hex(0x2d3239),
            raised: hex(0x22252a),
            chip: hex(0x22252a),
            hover: hex(0x282c33),
            active: hex(0x31363f),
            text: hex(0xf2f4f7),
            text_strong: hex(0xf2f4f7),
            muted: hex(0xb3b8c2),
            text3: hex(0x868c98),
            faint: hex(0x5d646f),
            border_strong: hex(0x454a54),
            input: hex(0x1b1e23),
            accent: ACTION,
            accent_text: Color32::WHITE,
            primary: hex(0x4287f5),
            primary_ink: hex(0x6ea2f7),
            primary_subtle: hex(0x1d3658),
            danger: hex(0xf05c66),
            danger_ink: hex(0xf37c84),
            danger_subtle: hex(0x46252b),
            ok: hex(0x36c976),
            ok_ink: hex(0x36c976),
            ok_subtle: hex(0x173b2a),
            warn_ink: hex(0xf2b74a),
            warn_subtle: hex(0x44341d),
            high: hex(0xf78c45),
            code_bg: hex(0x101214),
        }
    } else {
        Palette {
            dark,
            window: hex(0xf5f7fa),
            panel: Color32::WHITE,
            panel_border: hex(0xe3e7ed),
            raised: hex(0xf5f7fa),
            chip: hex(0xeceff3),
            hover: hex(0xeceff3),
            active: hex(0xeef3fc),
            text: hex(0x161a22),
            text_strong: hex(0x161a22),
            muted: hex(0x596273),
            text3: hex(0x7b8493),
            faint: hex(0xa3abb8),
            border_strong: hex(0xc7cfdb),
            input: Color32::WHITE,
            accent: ACTION,
            accent_text: Color32::WHITE,
            primary: hex(0x4287f5),
            primary_ink: hex(0x0c61e9),
            primary_subtle: hex(0xe6efff),
            danger: hex(0xf05c66),
            danger_ink: hex(0xc9131f),
            danger_subtle: hex(0xfde8ea),
            ok: hex(0x36c976),
            ok_ink: hex(0x207947),
            ok_subtle: hex(0xe7f9ed),
            warn_ink: hex(0x8f600a),
            warn_subtle: hex(0xfff4db),
            high: hex(0xf67d2c),
            code_bg: hex(0xf5f7fa),
        }
    }
}

pub fn lerp(a: Color32, b: Color32, t: f32) -> Color32 {
    let t = t.clamp(0.0, 1.0);
    let f = |x: u8, y: u8| (x as f32 + (y as f32 - x as f32) * t).round() as u8;
    Color32::from_rgba_unmultiplied(
        f(a.r(), b.r()),
        f(a.g(), b.g()),
        f(a.b(), b.b()),
        f(a.a(), b.a()),
    )
}

/// Sombra suave dos cartoes (0 8px 18px no escuro, 0 6px 16px no claro).
pub fn card_shadow(p: &Palette) -> egui::epaint::Shadow {
    if p.dark {
        egui::epaint::Shadow {
            offset: [0, 8],
            blur: 18,
            spread: 0,
            color: Color32::from_black_alpha(70),
        }
    } else {
        egui::epaint::Shadow {
            offset: [0, 6],
            blur: 16,
            spread: 0,
            color: Color32::from_rgba_unmultiplied(15, 23, 42, 22),
        }
    }
}

/// Sombra das listas suspensas (0 14px 36px).
pub fn popover_shadow(p: &Palette) -> egui::epaint::Shadow {
    egui::epaint::Shadow {
        offset: [0, 14],
        blur: 36,
        spread: 0,
        color: Color32::from_black_alpha(if p.dark { 150 } else { 40 }),
    }
}

/// A logo do Open-LLMs (brand/logo.svg: o mascote em balao de chat, com o brilho ciano), carregada uma vez.
pub fn logo(ui: &egui::Ui, rect: Rect) {
    let id = egui::Id::new("open-llms-logo");
    let tex = ui
        .ctx()
        .data_mut(|d| d.get_temp::<egui::TextureHandle>(id))
        .unwrap_or_else(|| {
            let img = image::load_from_memory(include_bytes!("../assets/logo.png"))
                .expect("assets/logo.png")
                .to_rgba8();
            let (w, h) = img.dimensions();
            let color =
                egui::ColorImage::from_rgba_unmultiplied([w as usize, h as usize], img.as_raw());
            let t = ui
                .ctx()
                .load_texture("logo", color, egui::TextureOptions::LINEAR);
            ui.ctx().data_mut(|d| d.insert_temp(id, t.clone()));
            t
        });
    ui.painter().image(
        tex.id(),
        rect,
        Rect::from_min_max(Pos2::ZERO, Pos2::new(1.0, 1.0)),
        Color32::WHITE,
    );
}

pub fn icon_data() -> egui::IconData {
    let img = image::load_from_memory(include_bytes!("../assets/logo.png"))
        .expect("assets/logo.png")
        .to_rgba8();
    let (width, height) = img.dimensions();
    egui::IconData {
        rgba: img.into_raw(),
        width,
        height,
    }
}

/// Barra de andamento: trilho discreto e o preenchimento no degrade da logo,
/// com as pontas redondas. frac < 0: sem total conhecido (faixa que anda).
pub fn progress(ui: &mut egui::Ui, p: &Palette, frac: f32, height: f32) {
    let w = ui.available_width();
    let (rect, _) = ui.allocate_exact_size(Vec2::new(w, height), Sense::hover());
    let r = CornerRadius::same((height / 2.0).round() as u8);
    ui.painter()
        .rect_filled(rect, r, if p.dark { p.active } else { p.chip });
    let (x0, x1) = if frac < 0.0 {
        let t = (ui.ctx().input(|i| i.time) as f32 * 0.8).fract();
        ui.ctx().request_repaint();
        let a = (t * 1.4 - 0.4).max(0.0);
        (a, (t * 1.4).min(1.0))
    } else {
        (0.0, frac.clamp(0.0, 1.0))
    };
    if x1 - x0 <= 0.0 {
        return;
    }
    let fill = Rect::from_min_max(
        Pos2::new(rect.left() + w * x0, rect.top()),
        Pos2::new(rect.left() + (w * x1).max(w * x0 + height), rect.bottom()),
    );
    // degrade na horizontal, em faixas finas (o egui nao tem degrade pronto)
    let n = ((fill.width() / 3.0) as usize).clamp(1, 200);
    let mut mesh = egui::Mesh::default();
    for k in 0..=n {
        let t = k as f32 / n as f32;
        let x = fill.left() + fill.width() * t;
        let c = lerp(GRAD_A, GRAD_B, x0 + (x1 - x0) * t);
        mesh.colored_vertex(Pos2::new(x, fill.top()), c);
        mesh.colored_vertex(Pos2::new(x, fill.bottom()), c);
        if k > 0 {
            let i = 2 * k as u32;
            mesh.add_triangle(i - 2, i - 1, i);
            mesh.add_triangle(i - 1, i, i + 1);
        }
    }
    // pontas redondas: recorta com dois circulos
    let painter = ui.painter().with_clip_rect(fill.expand(1.0));
    let inner = fill.shrink2(Vec2::new(height / 2.0, 0.0));
    if inner.width() > 0.0 {
        painter
            .with_clip_rect(Rect::from_min_max(
                Pos2::new(inner.left(), fill.top()),
                Pos2::new(inner.right(), fill.bottom()),
            ))
            .add(egui::Shape::mesh(mesh));
    }
    painter.circle_filled(
        Pos2::new(fill.left() + height / 2.0, fill.center().y),
        height / 2.0,
        lerp(GRAD_A, GRAD_B, x0),
    );
    painter.circle_filled(
        Pos2::new(fill.right() - height / 2.0, fill.center().y),
        height / 2.0,
        lerp(GRAD_A, GRAD_B, x1),
    );
}

/// Selo pequeno: fundo *_subtle com texto *_ink, canto de 6px.
pub fn badge(ui: &mut egui::Ui, text: &str, fg: Color32, bg: Color32) -> egui::Response {
    let galley = ui
        .painter()
        .layout_no_wrap(text.to_string(), strong(11.0), fg);
    let size = galley.size() + Vec2::new(12.0, 6.0);
    let (rect, resp) = ui.allocate_exact_size(size, Sense::hover());
    ui.painter().rect_filled(rect, CornerRadius::same(6), bg);
    ui.painter()
        .galley(rect.center() - galley.size() / 2.0, galley, fg);
    resp
}

/// Botao principal: #1864dc, texto branco, brilho azul embaixo; sobe 2px com
/// o mouse e afunda para 97% no clique.
pub fn primary_button(ui: &mut egui::Ui, p: &Palette, text: &str, enabled: bool) -> egui::Response {
    let galley = ui
        .painter()
        .layout_no_wrap(text.to_string(), strong(13.5), Color32::WHITE);
    let size = Vec2::new(galley.size().x + 28.0, 34.0);
    let (rect, resp) = ui.allocate_exact_size(
        size,
        if enabled {
            Sense::click()
        } else {
            Sense::hover()
        },
    );
    let ctx = ui.ctx().clone();
    let hov = ctx.animate_bool_with_time(resp.id.with("hov"), enabled && resp.hovered(), 0.2);
    let press = ctx.animate_bool_with_time(
        resp.id.with("press"),
        enabled && resp.is_pointer_button_down_on(),
        0.08,
    );
    let r = Rect::from_center_size(
        rect.center() + Vec2::new(0.0, -2.0 * hov * (1.0 - press)),
        rect.size() * (1.0 - 0.03 * press),
    );
    let radius = CornerRadius::same(8);
    if enabled {
        let sh = egui::epaint::Shadow {
            offset: [0, (6.0 + 6.0 * hov) as i8],
            blur: (14.0 + 10.0 * hov) as u8,
            spread: 0,
            color: p.primary.gamma_multiply(0.35 + 0.3 * hov),
        };
        ui.painter().add(sh.as_shape(r.shrink(4.0), radius));
    }
    let alpha = if enabled { 1.0 } else { 0.45 };
    ui.painter().rect_filled(
        r,
        radius,
        lerp(ACTION, Color32::WHITE, 0.10 * hov).gamma_multiply(alpha),
    );
    ui.painter().galley(
        r.center() - galley.size() / 2.0,
        galley,
        Color32::WHITE.gamma_multiply(alpha),
    );
    if enabled {
        resp.on_hover_cursor(egui::CursorIcon::PointingHand)
    } else {
        resp
    }
}

/// Botao discreto (contorno), do mesmo tamanho do principal.
pub fn ghost_button(ui: &mut egui::Ui, p: &Palette, text: &str, enabled: bool) -> egui::Response {
    let galley = ui
        .painter()
        .layout_no_wrap(text.to_string(), strong(13.5), p.text);
    let size = Vec2::new(galley.size().x + 28.0, 34.0);
    let (rect, resp) = ui.allocate_exact_size(
        size,
        if enabled {
            Sense::click()
        } else {
            Sense::hover()
        },
    );
    let ctx = ui.ctx().clone();
    let hov = ctx.animate_bool_with_time(resp.id.with("hov"), enabled && resp.hovered(), 0.2);
    let press = ctx.animate_bool_with_time(
        resp.id.with("press"),
        enabled && resp.is_pointer_button_down_on(),
        0.08,
    );
    let r = Rect::from_center_size(rect.center(), rect.size() * (1.0 - 0.03 * press));
    let radius = CornerRadius::same(8);
    let alpha = if enabled { 1.0 } else { 0.45 };
    ui.painter().rect_filled(
        r,
        radius,
        lerp(p.raised, p.hover, hov).gamma_multiply(alpha),
    );
    ui.painter().rect_stroke(
        r,
        radius,
        Stroke::new(1.0_f32, lerp(p.panel_border, p.border_strong, hov)),
        egui::StrokeKind::Inside,
    );
    ui.painter().galley(
        r.center() - galley.size() / 2.0,
        galley,
        p.text.gamma_multiply(alpha),
    );
    if enabled {
        resp.on_hover_cursor(egui::CursorIcon::PointingHand)
    } else {
        resp
    }
}

/// Rotulo de secao: 11px negrito, MAIUSCULAS, letras espacadas, cor text3.
pub fn section_label(ui: &mut egui::Ui, p: &Palette, text: &str) {
    let spaced: String = text
        .to_uppercase()
        .chars()
        .flat_map(|c| [c, '\u{200A}'])
        .collect();
    ui.label(
        egui::RichText::new(spaced)
            .font(strong(11.0))
            .color(p.text3),
    );
}

pub fn body(size: f32) -> FontId {
    FontId::new(size, FontFamily::Proportional)
}
pub fn strong(size: f32) -> FontId {
    FontId::new(size, FontFamily::Name("semibold".into()))
}
pub fn mono(size: f32) -> FontId {
    FontId::new(size, FontFamily::Monospace)
}
pub fn icon_font(size: f32) -> FontId {
    FontId::new(size, FontFamily::Name("icons".into()))
}

/// Segoe Fluent / MDL2 icon code points.
#[cfg(windows)]
pub mod ic {
    pub const SIDEBAR: char = '\u{E90C}';
    pub const CHAT: char = '\u{E8BD}';
    pub const SEARCH: char = '\u{E721}';
    pub const BOOKMARK: char = '\u{E8A4}';
    pub const GRID: char = '\u{F0E2}';
    pub const CHEVRON: char = '\u{E70D}';
    pub const FILTER: char = '\u{E71C}';
    pub const ARCHIVE: char = '\u{E7B8}';
    pub const SETTINGS: char = '\u{E713}';
    pub const FOLDER: char = '\u{E8B7}';
    pub const LAPTOP: char = '\u{E7F8}';
    pub const BRANCH: char = '\u{E8AB}';
    pub const ADD: char = '\u{E710}';
    pub const CODE: char = '\u{E943}';
    pub const PLAN: char = '\u{E82F}';
    pub const ASK: char = '\u{E897}';
    pub const DEBUG: char = '\u{EBE8}';
    pub const ROBOT: char = '\u{E99A}';
    pub const HAND: char = '\u{E7C9}';
    pub const AUTO: char = '\u{E945}';
    pub const TERMINAL: char = '\u{E756}';
    pub const NOTEBOOK: char = '\u{E8F1}';
    pub const GLOBE: char = '\u{E774}';
    pub const FILES: char = '\u{E8C8}';
    pub const DOC: char = '\u{E8A5}';
    pub const MIN: char = '\u{E921}';
    pub const MAX: char = '\u{E922}';
    pub const RESTORE: char = '\u{E923}';
    pub const CLOSE: char = '\u{E8BB}';
    pub const COPY: char = '\u{E8C8}';
    pub const CHECK: char = '\u{E73E}';
    pub const CANCEL: char = '\u{E711}';
    pub const PLAY: char = '\u{E768}';
    pub const REFRESH: char = '\u{E72C}';
    pub const DELETE: char = '\u{E74D}';
    pub const BACK: char = '\u{E72B}';
    pub const OPEN: char = '\u{E8A7}';
    pub const STAR: char = '\u{E734}';
    pub const TRAIN: char = '\u{E7BE}';
    pub const CONVERT: char = '\u{E8AB}';
}

/// Phosphor (licenca MIT), no Mac e no Linux, onde a fonte da Segoe nao existe.
#[cfg(not(windows))]
pub mod ic {
    pub const SIDEBAR: char = '\u{EAB6}';
    pub const CHAT: char = '\u{E168}';
    pub const SEARCH: char = '\u{E30C}';
    pub const BOOKMARK: char = '\u{E0EA}';
    pub const GRID: char = '\u{E464}';
    pub const CHEVRON: char = '\u{E136}';
    pub const FILTER: char = '\u{E266}';
    pub const ARCHIVE: char = '\u{E00C}';
    pub const SETTINGS: char = '\u{E270}';
    pub const FOLDER: char = '\u{E24A}';
    pub const LAPTOP: char = '\u{E586}';
    pub const BRANCH: char = '\u{E278}';
    pub const ADD: char = '\u{E3D4}';
    pub const CODE: char = '\u{E1BC}';
    pub const PLAN: char = '\u{EADC}';
    pub const ASK: char = '\u{E3E8}';
    pub const DEBUG: char = '\u{E5F4}';
    pub const ROBOT: char = '\u{E762}';
    pub const HAND: char = '\u{E298}';
    pub const AUTO: char = '\u{E2DE}';
    pub const TERMINAL: char = '\u{EAE8}';
    pub const NOTEBOOK: char = '\u{E34E}';
    pub const GLOBE: char = '\u{E288}';
    pub const FILES: char = '\u{E710}';
    pub const DOC: char = '\u{E230}';
    pub const MIN: char = '\u{E32A}';
    pub const MAX: char = '\u{E45E}';
    pub const RESTORE: char = '\u{E1CE}';
    pub const CLOSE: char = '\u{E4F6}';
    pub const COPY: char = '\u{E1CA}';
    pub const CHECK: char = '\u{E182}';
    pub const CANCEL: char = '\u{E4F6}';
    pub const PLAY: char = '\u{E3D0}';
    pub const REFRESH: char = '\u{E036}';
    pub const DELETE: char = '\u{E4A6}';
    pub const BACK: char = '\u{E058}';
    pub const OPEN: char = '\u{E5DE}';
    pub const STAR: char = '\u{E46A}';
    pub const TRAIN: char = '\u{E762}';
    pub const CONVERT: char = '\u{E094}';
}

pub fn apply(ctx: &egui::Context, dark: bool) {
    let p = palette(dark);
    let mut v = if dark {
        egui::Visuals::dark()
    } else {
        egui::Visuals::light()
    };
    v.panel_fill = p.window;
    v.window_fill = if dark { p.raised } else { Color32::WHITE };
    v.window_stroke = Stroke::new(1.0_f32, p.panel_border);
    v.window_corner_radius = CornerRadius::same(14);
    v.window_shadow = popover_shadow(&p);
    v.popup_shadow = popover_shadow(&p);
    v.menu_corner_radius = CornerRadius::same(14);
    v.extreme_bg_color = p.input;
    v.faint_bg_color = p.chip;
    v.code_bg_color = p.code_bg;
    v.override_text_color = None;
    v.selection.bg_fill = p.primary.gamma_multiply(0.45);
    v.selection.stroke = Stroke::new(1.0_f32, p.primary);
    v.hyperlink_color = p.primary_ink;
    v.warn_fg_color = p.warn_ink;
    v.error_fg_color = p.danger_ink;
    for w in [
        &mut v.widgets.inactive,
        &mut v.widgets.hovered,
        &mut v.widgets.active,
        &mut v.widgets.open,
    ] {
        w.corner_radius = CornerRadius::same(10);
    }
    v.widgets.inactive.bg_fill = p.chip;
    v.widgets.inactive.weak_bg_fill = p.chip;
    v.widgets.inactive.bg_stroke = Stroke::new(1.0_f32, p.panel_border);
    v.widgets.inactive.fg_stroke = Stroke::new(1.0_f32, p.text);
    v.widgets.hovered.bg_fill = p.hover;
    v.widgets.hovered.weak_bg_fill = p.hover;
    v.widgets.hovered.bg_stroke = Stroke::new(1.0_f32, p.border_strong);
    v.widgets.hovered.fg_stroke = Stroke::new(1.0_f32, p.text);
    v.widgets.active.bg_fill = p.active;
    v.widgets.active.weak_bg_fill = p.active;
    v.widgets.active.fg_stroke = Stroke::new(1.0_f32, p.text);
    v.widgets.open.bg_fill = p.active;
    v.widgets.open.weak_bg_fill = p.active;
    v.widgets.noninteractive.bg_stroke = Stroke::new(1.0_f32, p.panel_border);
    v.widgets.noninteractive.fg_stroke = Stroke::new(1.0_f32, p.text);
    ctx.set_visuals(v);
    ctx.style_mut(|s| {
        s.spacing.item_spacing = egui::vec2(8.0, 6.0);
        s.spacing.button_padding = egui::vec2(12.0, 6.0);
        s.spacing.interact_size.y = 30.0;
        s.animation_time = 0.15;
        s.text_styles.insert(egui::TextStyle::Body, body(14.0));
        s.text_styles.insert(egui::TextStyle::Button, body(14.0));
        s.text_styles.insert(egui::TextStyle::Heading, strong(24.0));
        s.text_styles.insert(egui::TextStyle::Small, body(12.0));
        s.text_styles.insert(egui::TextStyle::Monospace, mono(13.0));
    });
}

pub fn install_fonts(ctx: &egui::Context) {
    use std::sync::Arc;
    let mut fonts = egui::FontDefinitions::default();
    let dir = std::env::var("WINDIR").unwrap_or_else(|_| "C:\\Windows".into()) + "\\Fonts\\";
    let mut load = |name: &str, files: &[&str]| -> bool {
        for f in files {
            if let Ok(bytes) = std::fs::read(format!("{dir}{f}")) {
                fonts
                    .font_data
                    .insert(name.to_owned(), Arc::new(egui::FontData::from_owned(bytes)));
                return true;
            }
        }
        false
    };
    let has_ui = load("ui", &["segoeui.ttf"]);
    let has_sb = load("ui-semibold", &["seguisb.ttf", "segoeuib.ttf"]);
    let has_sym = load("symbols", &["seguisym.ttf"]);
    #[cfg(windows)]
    let has_icons = load("icons", &["SegoeIcons.ttf", "segmdl2.ttf"]);
    let has_mono = load("mono", &["CascadiaMono.ttf", "consola.ttf"]);
    #[cfg(not(windows))]
    let has_icons = {
        fonts.font_data.insert(
            "icons".to_owned(),
            Arc::new(egui_phosphor::Variant::Regular.font_data()),
        );
        true
    };

    let base_prop = fonts
        .families
        .get(&FontFamily::Proportional)
        .cloned()
        .unwrap_or_default();
    let mut prop = Vec::new();
    if has_ui {
        prop.push("ui".to_owned());
    }
    prop.extend(base_prop.iter().cloned());
    if has_sym {
        prop.push("symbols".to_owned());
    }
    if has_icons {
        prop.push("icons".to_owned());
    }
    fonts
        .families
        .insert(FontFamily::Proportional, prop.clone());

    let mut semi = Vec::new();
    if has_sb {
        semi.push("ui-semibold".to_owned());
    }
    semi.extend(prop.iter().cloned());
    fonts
        .families
        .insert(FontFamily::Name("semibold".into()), semi);

    let mut icons = Vec::new();
    if has_icons {
        icons.push("icons".to_owned());
    }
    icons.extend(prop.iter().cloned());
    fonts
        .families
        .insert(FontFamily::Name("icons".into()), icons);

    if has_mono {
        let mut m = vec!["mono".to_owned()];
        m.extend(
            fonts
                .families
                .get(&FontFamily::Monospace)
                .cloned()
                .unwrap_or_default(),
        );
        fonts.families.insert(FontFamily::Monospace, m);
    }
    ctx.set_fonts(fonts);
}

/// Margem de dentro dos campos de texto: o texto respira e o campo fica da
/// altura dos botoes ao lado.
pub const FIELD: egui::Margin = egui::Margin {
    left: 12,
    right: 12,
    top: 8,
    bottom: 8,
};

/// Botao pequeno das acoes de um cartao (Abrir pasta, Editar, Apagar...).
pub fn small_button(ui: &mut egui::Ui, p: &Palette, text: &str) -> egui::Response {
    let galley = ui
        .painter()
        .layout_no_wrap(text.to_string(), strong(13.0), p.text);
    let size = Vec2::new(galley.size().x + 24.0, 30.0);
    let (rect, resp) = ui.allocate_exact_size(size, Sense::click());
    let ctx = ui.ctx().clone();
    let hov = ctx.animate_bool_with_time(resp.id.with("hov"), resp.hovered(), 0.15);
    let press = ctx.animate_bool_with_time(
        resp.id.with("press"),
        resp.is_pointer_button_down_on(),
        0.08,
    );
    let r = Rect::from_center_size(rect.center(), rect.size() * (1.0 - 0.03 * press));
    let radius = CornerRadius::same(8);
    ui.painter()
        .rect_filled(r, radius, lerp(p.chip, p.hover, hov));
    ui.painter().rect_stroke(
        r,
        radius,
        Stroke::new(1.0_f32, lerp(p.panel_border, p.border_strong, hov)),
        egui::StrokeKind::Inside,
    );
    ui.painter()
        .galley(r.center() - galley.size() / 2.0, galley, p.text);
    resp.on_hover_cursor(egui::CursorIcon::PointingHand)
}

/// Interruptor de ligar e desligar, no lugar da caixinha de marcar.
pub fn switch(ui: &mut egui::Ui, p: &Palette, on: &mut bool) -> egui::Response {
    let (rect, mut resp) = ui.allocate_exact_size(Vec2::new(38.0, 22.0), Sense::click());
    if resp.clicked() {
        *on = !*on;
        resp.mark_changed();
    }
    let t = ui
        .ctx()
        .animate_bool_with_time(resp.id.with("on"), *on, 0.15);
    let hov = ui
        .ctx()
        .animate_bool_with_time(resp.id.with("hov"), resp.hovered(), 0.15);
    let track = lerp(lerp(p.chip, p.hover, hov), ACTION, t);
    let radius = CornerRadius::same(11);
    ui.painter().rect_filled(rect, radius, track);
    ui.painter().rect_stroke(
        rect,
        radius,
        Stroke::new(1.0_f32, lerp(p.border_strong, ACTION, t)),
        egui::StrokeKind::Inside,
    );
    let x = egui::lerp((rect.left() + 11.0)..=(rect.right() - 11.0), t);
    ui.painter().circle_filled(
        egui::pos2(x, rect.center().y),
        8.0,
        lerp(p.text3, Color32::WHITE, t),
    );
    resp.widget_info(|| egui::WidgetInfo::selected(egui::WidgetType::Checkbox, true, *on, ""));
    resp.on_hover_cursor(egui::CursorIcon::PointingHand)
}

/// Interruptor com o texto ao lado (clicar no texto tambem liga e desliga).
pub fn switch_label(ui: &mut egui::Ui, p: &Palette, on: &mut bool, text: &str) -> egui::Response {
    ui.horizontal(|ui| {
        let mut r = switch(ui, p, on);
        ui.add_space(4.0);
        let l =
            ui.add(egui::Label::new(egui::RichText::new(text).color(p.text)).sense(Sense::click()));
        if l.clicked() {
            *on = !*on;
            r.mark_changed();
        }
        r
    })
    .inner
}
