use std::{env, fs, path::PathBuf, process::Command};

fn build_go() {
    let (arch, abi, compiler) = match env::var("CARGO_CFG_TARGET_ARCH").unwrap().as_str() {
        "aarch64" => ("arm64", "arm64-v8a", "aarch64-linux-android"),
        "x86_64" => ("amd64", "x86_64", "x86_64-linux-android"),
        other => panic!("Unsupported Android target: {other}"),
    };
    let root = PathBuf::from(env::var_os("CARGO_MANIFEST_DIR").unwrap());
    let project = root.parent().unwrap();
    let ndk = PathBuf::from(env::var_os("NDK_HOME").expect("Set NDK_HOME"));
    let host = match env::consts::OS {
        "linux" => "linux-x86_64",
        "macos" => "darwin-x86_64",
        other => panic!("Unsupported Android build host: {other}"),
    };
    let cc = ndk.join(format!(
        "toolchains/llvm/prebuilt/{host}/bin/{compiler}24-clang"
    ));
    let libs = root.join("gen/android/app/src/main/jniLibs").join(abi);
    fs::create_dir_all(&libs).unwrap();
    for entry in fs::read_dir(project).unwrap() {
        let path = entry.unwrap().path();
        if path
            .extension()
            .is_some_and(|ext| ext == "go" || ext == "mod" || ext == "sum")
        {
            println!("cargo:rerun-if-changed={}", path.display());
        }
    }
    println!("cargo:rerun-if-env-changed=NDK_HOME");
    let version = env!("CARGO_PKG_VERSION");
    let status = Command::new("go")
        .current_dir(project)
        .env("GOOS", "android")
        .env("GOARCH", arch)
        .env("CGO_ENABLED", "1")
        .env("CC", cc)
        .args(["build", "-buildmode=c-shared", "-trimpath", "-ldflags"])
        .arg(format!(
            "-s -w -X main.currentVersion={version} -extldflags=-Wl,-soname,libration_go.so"
        ))
        .arg("-o")
        .arg(libs.join("libration_go.so"))
        .arg(".")
        .status()
        .expect("Go compiler required");
    assert!(status.success(), "Go Android build failed");
    println!("cargo:rustc-link-search=native={}", libs.display());
    println!("cargo:rustc-link-lib=dylib=ration_go");
}

fn main() {
    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("android") {
        build_go();
    }
    tauri_build::build()
}
