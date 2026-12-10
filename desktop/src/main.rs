#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]
mod agent;
mod app;
mod brain;
mod coach;
mod converter;
mod engine;
mod llm;
mod mcp;
mod mcp_auth;
#[cfg(test)]
mod medir;
mod model;
mod openrouter;
mod pages;
mod panes;
mod plugins;
mod skills;
mod theme;
mod tools;
mod update;

use eframe::egui;
use std::path::PathBuf;

fn main() -> eframe::Result<()> {
    let args: Vec<String> = std::env::args().collect();
    update::cleanup();
    // --atualizar: confere e instala a versao nova sem abrir a janela
    if args.iter().any(|a| a == "--atualizar") {
        match update::check_and_install() {
            Ok(Some(v)) => println!("Pronto: instalei a {v}. Ela vale na próxima vez que abrir."),
            Ok(None) => println!("Já está na última versão ({}).", update::current()),
            Err(e) => {
                eprintln!("Não consegui atualizar: {e}");
                std::process::exit(1);
            }
        }
        return Ok(());
    }
    let shot = args
        .iter()
        .position(|a| a == "--screenshot")
        .and_then(|i| args.get(i + 1))
        .map(PathBuf::from);

    // --tamanho LxA: tamanho da janela (as fotos de teste usam 1360 e 900 de largura)
    let size = args
        .iter()
        .position(|a| a == "--tamanho")
        .and_then(|i| args.get(i + 1))
        .and_then(|t| t.split_once('x'))
        .and_then(|(w, h)| Some([w.parse::<f32>().ok()?, h.parse::<f32>().ok()?]))
        .unwrap_or([1360.0, 880.0]);
    let mut vp = egui::ViewportBuilder::default()
        .with_title("Open-LLMs")
        .with_app_id("open-llms-app")
        .with_inner_size(size)
        .with_min_inner_size([900.0, 600.0])
        .with_decorations(false)
        .with_resizable(true)
        .with_icon(theme::icon_data());
    if shot.is_some() {
        vp = vp.with_active(false);
        #[cfg(windows)]
        {
            vp = vp.with_window_level(egui::WindowLevel::AlwaysOnBottom);
        }
    }
    #[allow(unused_mut)]
    let mut options = eframe::NativeOptions {
        viewport: vp,
        ..Default::default()
    };
    #[cfg(target_os = "macos")]
    if shot.is_some() {
        use winit::platform::macos::EventLoopBuilderExtMacOS;
        options.event_loop_builder = Some(Box::new(|b| {
            b.with_activate_ignoring_other_apps(false);
        }));
    }
    eframe::run_native(
        "Open-LLMs",
        options,
        Box::new(move |cc| Ok(Box::new(app::App::new(cc, shot)))),
    )
}
