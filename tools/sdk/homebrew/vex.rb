# The Vex SDK: the vex command, its standard library, runtime and docs, and
# on Linux the C toolchain it builds programs with.
class Vex < Formula
  desc "Compiled, statically typed language for native programs"
  homepage "https://vexlang.web.app"
  license any_of: ["Apache-2.0", "MIT"]

  on_macos do
    on_arm do
      url "https://github.com/vex-language/vex-lang/releases/download/v{{VERSION}}/vex-sdk-{{VERSION}}-macos-arm64.tar.xz"
      sha256 "{{SHA256_MACOS_ARM64}}"
    end
    on_intel do
      url "https://github.com/vex-language/vex-lang/releases/download/v{{VERSION}}/vex-sdk-{{VERSION}}-macos-x64.tar.xz"
      sha256 "{{SHA256_MACOS_X64}}"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/vex-language/vex-lang/releases/download/v{{VERSION}}/vex-sdk-{{VERSION}}-linux-x64.tar.xz"
      sha256 "{{SHA256_LINUX_X64}}"
    end
    on_arm do
      url "https://github.com/vex-language/vex-lang/releases/download/v{{VERSION}}/vex-sdk-{{VERSION}}-linux-arm64.tar.xz"
      sha256 "{{SHA256_LINUX_ARM64}}"
    end
  end

  def install
    libexec.install Dir["*"]
    bin.install_symlink libexec/"bin/vex"
  end

  def caveats
    on_macos do
      <<~EOS
        Vex builds programs with Apple's Command Line Tools. If they're missing:
          xcode-select --install
        Check your setup with:
          vex doctor
      EOS
    end
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/vex version")
    (testpath/"hello.vx").write <<~EOS
      fn main() {
          println("hello {1 + 2}")
      }
    EOS
    assert_equal "hello 3\n", shell_output("#{bin}/vex run #{testpath}/hello.vx")
  end
end
