// Code generated from go-enry v2.9.6 (linguist) data for the editor modes DetectLanguage can return; DO NOT EDIT.

package utils

// modeByFilename maps an exact base file name to an editor mode.
func modeByFilename(name string) (string, bool) {
	switch name {
	case "riemann.config":
		return "clojure", true
	case "Containerfile", "Dockerfile":
		return "dockerfile", true
	case "mix.lock":
		return "elixir", true
	case "Emakefile", "rebar.config", "rebar.config.lock", "rebar.lock":
		return "erlang", true
	case ".buckconfig", ".coveragerc", ".editorconfig", ".flake8", ".gitconfig", ".gitmodules", ".pylintrc", ".shellcheckrc",
		"buildozer.spec", "pylintrc", "suite.rc", "vlcrc":
		return "ini", true
	case ".babelrc", ".devcontainer.json", ".eslintrc.json", ".jscsrc", ".jshintrc", ".jslintrc", ".oxlintrc.json", ".swcrc",
		"Jakefile", "api-extractor.json", "devcontainer.json", "installscript.qs", "jsconfig.json", "language-configuration.json", "toolchain_installscript.qs", "tsconfig.json",
		"tslint.json":
		return "javascript", true
	case ".all-contributorsrc", ".arcconfig", ".auto-changelog", ".c8rc", ".htmlhintrc", ".imgbotconfig", ".nycrc", ".tern-config",
		".tern-project", ".watchmanconfig", "MODULE.bazel.lock", "Notebook", "Package.resolved", "Pipfile.lock", "bun.lock", "composer.lock",
		"deno.lock", "flake.lock", "mcmod.info":
		return "json", true
	case ".luacheckrc":
		return "lua", true
	case "contents.lr":
		return "markdown", true
	case "nginx.conf":
		return "nginx", true
	case ".latexmkrc", "Makefile.PL", "Rexfile", "ack", "cpanfile", "latexmkrc":
		return "perl", true
	case ".php", ".php_cs", ".php_cs.dist", "Phakefile":
		return "php", true
	case ".gclient", "DEPS", "SConscript", "SConstruct", "wscript":
		return "python", true
	case ".irbrc", ".pryrc", ".simplecov", "Appraisals", "Berksfile", "Brewfile", "Buildfile", "Capfile",
		"Dangerfile", "Deliverfile", "Fastfile", "Gemfile", "Guardfile", "Jarfile", "Mavenfile", "Podfile",
		"Puppetfile", "Rakefile", "Snapfile", "Steepfile", "Thorfile", "Vagrantfile", "buildfile":
		return "ruby", true
	case ".ackrc", ".bash_aliases", ".bash_functions", ".bash_history", ".bash_logout", ".bash_profile", ".bashrc", ".cshrc",
		".envrc", ".flaskenv", ".kshrc", ".login", ".profile", ".rspec", ".tmux.conf", ".xinitrc",
		".xsession", ".yardopts", ".zlogin", ".zlogout", ".zprofile", ".zshenv", ".zshrc", "9fs",
		"APKBUILD", "PKGBUILD", "ackrc", "bash_aliases", "bash_logout", "bash_profile", "bashrc", "cshrc",
		"gradlew", "kshrc", "login", "man", "mocha.opts", "mvnw", "profile", "tmux.conf",
		"xinitrc", "xsession", "zlogin", "zlogout", "zprofile", "zshenv", "zshrc":
		return "shell", true
	case ".JUSTFILE", ".Justfile", ".Rprofile", ".XCompose", ".abbrev_defs", ".atomignore", ".babelignore", ".browserslistrc",
		".bzrignore", ".coffeelintignore", ".curlrc", ".cvsignore", ".dir_colors", ".dircolors", ".dockerignore", ".easignore",
		".eleventyignore", ".emacs", ".emacs.desktop", ".env", ".env.ci", ".env.dev", ".env.development", ".env.development.local",
		".env.example", ".env.local", ".env.prod", ".env.production", ".env.sample", ".env.staging", ".env.template", ".env.test",
		".env.testing", ".eslintignore", ".exrc", ".factor-boot-rc", ".factor-rc", ".git-blame-ignore-revs", ".gitattributes", ".gitignore",
		".gn", ".gnus", ".gvimrc", ".htaccess", ".ignore", ".inputrc", ".justfile", ".markdownlintignore",
		".nanorc", ".nodemonignore", ".npmignore", ".npmrc", ".nvimrc", ".prettierignore", ".scalafix.conf", ".scalafmt.conf",
		".spacemacs", ".stylelintignore", ".tm_properties", ".vercelignore", ".vimrc", ".viper", ".vscodeignore", ".wgetrc",
		"Android.bp", "BSDmakefile", "BUCK", "BUILD", "BUILD.bazel", "CITATION", "CITATIONS", "CMakeLists.txt",
		"CODEOWNERS", "COMMIT_EDITMSG", "COPYING", "COPYING.regex", "COPYRIGHT.regex", "Caddyfile", "Cakefile", "Cargo.lock",
		"Cargo.toml.orig", "Cask", "DIR_COLORS", "Earthfile", "Eask", "FONTLOG", "Fakefile", "GNUmakefile",
		"Gemfile.lock", "Gopkg.lock", "HOSTS", "INSTALL", "INSTALL.mysql", "JUSTFILE", "Jenkinsfile", "Justfile",
		"Kbuild", "LICENSE", "LICENSE.mysql", "Lexer.x", "MANIFEST.MF", "MD5SUMS", "MODULE.bazel", "Makefile",
		"Makefile.am", "Makefile.boot", "Makefile.frag", "Makefile.in", "Makefile.inc", "Makefile.wat", "Modulefile", "NEWS",
		"Nukefile", "Pipfile", "Procfile", "Project.ede", "README.me", "README.mysql", "README.nss", "ROOT",
		"SHA1SUMS", "SHA256SUMS", "SHA256SUMS.txt", "SHA512SUMS", "Singularity", "Slakefile", "Snakefile", "Tiltfile",
		"WORKSPACE", "WORKSPACE.bazel", "WORKSPACE.bzlmod", "XCompose", "_curlrc", "_dir_colors", "_dircolors", "_emacs",
		"_helpers.tpl", "_redirects", "_vimrc", "abbrev_defs", "apache2.conf", "browserslist", "cabal.config", "cabal.project",
		"checksums.txt", "cksums", "click.me", "configure.ac", "crontab", "delete.me", "descrip.mmk", "descrip.mms",
		"dev-requirements.txt", "dir_colors", "dune-project", "encodings.dir", "eqnrc", "expr-dist", "file_contexts", "firestore.rules",
		"fonts.alias", "fonts.dir", "fonts.scale", "fp-lib-table", "genfs_contexts", "gitignore-global", "gitignore_global", "go.mod",
		"go.sum", "go.work", "go.work.sum", "gradlew.bat", "gvimrc", "haproxy.cfg", "hosts", "hosts.txt",
		"httpd.conf", "initial_sids", "inputrc", "justfile", "kakrc", "kcl.mod", "kcl.mod.lock", "keep.me",
		"language-subtag-registry.txt", "ld.script", "lexer.x", "m3makefile", "m3overrides", "makefile", "makefile.sco", "md5sum.txt",
		"meson.build", "meson_options.txt", "mkfile", "mmn", "mmt", "mvnw.cmd", "nanorc", "nextflow.config",
		"nim.cfg", "nvimrc", "owh", "package.mask", "package.use.mask", "package.use.stable.mask", "pdm.lock", "poetry.lock",
		"port_contexts", "project.godot", "read.me", "readme.1st", "requirements-dev.txt", "requirements.lock.txt", "requirements.txt", "robots.txt",
		"security_classes", "ssh-config", "ssh_config", "sshconfig", "sshconfig.snip", "sshd-config", "sshd_config", "starfield",
		"test.me", "torrc", "troffrc", "troffrc-end", "use.mask", "use.stable.mask", "uv.lock", "vimrc",
		"xcompose", "xmake.lua":
		return "text", true
	case ".classpath", ".cproject", ".project", "App.config", "NuGet.config", "Settings.StyleCop", "Web.Debug.config", "Web.Release.config",
		"Web.config", "ant.xml", "build.xml", "packages.config", "pom.xml":
		return "xml", true
	case ".clang-format", ".clang-tidy", ".clangd", ".gemrc", "CITATION.cff", "glide.lock", "pixi.lock", "yarn.lock":
		return "yaml", true
	}
	return "", false
}

// modeByExtension maps a lower-case extension (with dot) to an editor mode.
func modeByExtension(ext string) (string, bool) {
	switch ext {
	case ".abap":
		return "abap", true
	case ".apex", ".cls", ".trigger":
		return "apex", true
	case ".boot", ".cl2", ".clj", ".cljc", ".cljs", ".cljs.hl", ".cljscm", ".cljx",
		".edn", ".hic", ".rg", ".wisp":
		return "clojure", true
	case ".c", ".c++", ".c3", ".cats", ".cc", ".cp", ".cpp", ".cppm",
		".csc", ".cu", ".cuh", ".cxx", ".dm", ".edc", ".gsc", ".gsh",
		".h", ".h++", ".h.in", ".hc", ".hh", ".hip", ".hpp", ".hxx",
		".idc", ".inl", ".ino", ".ipp", ".ispc", ".ixx", ".metal", ".mq4",
		".mq5", ".mqh", ".nss", ".nut", ".opencl", ".swg", ".swig", ".tcc",
		".tpp", ".txx", ".upc", ".xbm", ".xc", ".xpm", ".xs":
		return "cpp", true
	case ".cake", ".cs", ".cs.pp", ".csx", ".eq", ".linq", ".uno":
		return "csharp", true
	case ".css":
		return "css", true
	case ".dart":
		return "dart", true
	case ".containerfile", ".dockerfile":
		return "dockerfile", true
	case ".ex", ".exs":
		return "elixir", true
	case ".app", ".app.src", ".erl", ".escript", ".hrl", ".xrl", ".yrl":
		return "erlang", true
	case ".fs", ".fsi", ".fsx":
		return "fsharp", true
	case ".go":
		return "go", true
	case ".gql", ".graphql", ".graphqls":
		return "graphql", true
	case ".handlebars", ".hbs":
		return "handlebars", true
	case ".hcl", ".nomad", ".tf", ".tfvars", ".tofu":
		return "hcl", true
	case ".edge", ".hta", ".htm", ".html", ".html.hl", ".kit", ".mtml", ".riot",
		".svelte", ".xht", ".xhtml":
		return "html", true
	case ".cfg", ".cnf", ".cylc", ".dof", ".editorconfig", ".gitconfig", ".ini", ".lektorproject",
		".outjob", ".pcbdoc", ".prefs", ".prjpcb", ".reg", ".schdoc", ".sfv", ".url":
		return "ini", true
	case ".ck", ".j", ".jav", ".java", ".jsh", ".uc":
		return "java", true
	case "._js", ".bones", ".cjs", ".code-snippets", ".code-workspace", ".cy", ".es", ".es6",
		".gjs", ".jake", ".javascript", ".js", ".js.erb", ".jsb", ".jscad", ".jsfl",
		".jslib", ".jsm", ".jsonc", ".jsonld", ".jspre", ".jss", ".jsx", ".mjs",
		".njs", ".pac", ".peggy", ".pegjs", ".sjs", ".snap", ".ssjs", ".sublime-build",
		".sublime-color-scheme", ".sublime-commands", ".sublime-completions", ".sublime-keymap", ".sublime-macro", ".sublime-menu", ".sublime-mousemap", ".sublime-project",
		".sublime-settings", ".sublime-theme", ".sublime-workspace", ".sublime_metrics", ".sublime_session", ".tsconfig.json", ".xsjs", ".xsjslib":
		return "javascript", true
	case ".4dform", ".4dproject", ".avsc", ".epj", ".geojson", ".gltf", ".har", ".ipynb",
		".json", ".json-tmlanguage", ".json.example", ".jsonl", ".maxhelp", ".maxpat", ".maxproj", ".mcmeta",
		".mxt", ".pat", ".sarif", ".tfstate", ".tfstate.backup", ".topojson", ".webapp", ".webmanifest",
		".yyp":
		return "json", true
	case ".jl":
		return "julia", true
	case ".kt", ".ktm", ".kts":
		return "kotlin", true
	case ".less":
		return "less", true
	case ".lua", ".luau", ".nse", ".p8", ".pd_lua", ".rbxs", ".rockspec", ".wlua":
		return "lua", true
	case ".apib", ".livemd", ".markdown", ".md", ".mdown", ".mdwn", ".mkd", ".mkdn",
		".mkdown", ".qmd", ".rmd", ".ronn", ".svx", ".workbook":
		return "markdown", true
	case ".mdx":
		return "mdx", true
	case ".nginx", ".nginxconf", ".vhost":
		return "nginx", true
	case ".alg", ".cps", ".dfm", ".dpr", ".ligo", ".lpr", ".pas", ".pascal",
		".pp":
		return "pascal", true
	case ".cgi", ".perl", ".ph", ".pl", ".plx", ".pm", ".psgi", ".t":
		return "perl", true
	case ".aw", ".ctp", ".inc", ".php", ".php3", ".php4", ".php5", ".phps",
		".phpt":
		return "php", true
	case ".ps1", ".psd1", ".psm1":
		return "powershell", true
	case ".properties":
		return "properties", true
	case ".proto":
		return "protobuf", true
	case ".gyp", ".gypi", ".lmi", ".py", ".py3", ".pyde", ".pyi", ".pyp",
		".pyt", ".pyw", ".tac", ".wsgi", ".xpy":
		return "python", true
	case ".builder", ".druby", ".duby", ".eye", ".gemspec", ".god", ".jbuilder", ".mirah",
		".mspec", ".pluginspec", ".podspec", ".prawn", ".rabl", ".rake", ".rb", ".rbi",
		".rbs", ".rbuild", ".rbw", ".rbx", ".ru", ".ruby", ".tftpl", ".thor",
		".watchr":
		return "ruby", true
	case ".rs", ".rs.in":
		return "rust", true
	case ".kojo", ".sbt", ".sc", ".scala":
		return "scala", true
	case ".scss":
		return "scss", true
	case ".bash", ".bats", ".command", ".csh", ".ebuild", ".eclass", ".ksh", ".sbatch",
		".sh", ".sh-session", ".sh.in", ".slurm", ".tcsh", ".tmux", ".tool", ".zsh",
		".zsh-theme":
		return "shell", true
	case ".ddl", ".mysql", ".prc", ".sql", ".tab", ".udf", ".viw":
		return "sql", true
	case ".swift":
		return "swift", true
	case ".1", ".1in", ".1m", ".1x", ".2", ".2da", ".3", ".3in",
		".3m", ".3p", ".3pm", ".3qt", ".3x", ".4", ".4dm", ".4gl",
		".4th", ".5", ".6", ".6pl", ".6pm", ".7", ".8", ".8xp",
		".8xp.txt", ".9", "._coffee", "._ls", ".a51", ".abnf", ".action", ".ada",
		".adb", ".ado", ".adoc", ".adp", ".ads", ".afm", ".agc", ".agda",
		".ahk", ".ahkl", ".aidl", ".aj", ".ak", ".al", ".als", ".ampl",
		".angelscript", ".antlers.html", ".antlers.php", ".antlers.xml", ".apacheconf", ".apl", ".applescript", ".arc",
		".arpa", ".arr", ".as", ".asax", ".asc", ".asciidoc", ".ascx", ".asd",
		".asddls", ".ash", ".ashx", ".asl", ".asm", ".asmx", ".asn", ".asn1",
		".asp", ".aspx", ".astro", ".asy", ".au3", ".aug", ".auk", ".aux",
		".avdl", ".awk", ".axd", ".axi", ".axi.erb", ".axs", ".axs.erb", ".b",
		".bal", ".bat", ".bb", ".bbappend", ".bbclass", ".bbx", ".bdf", ".bdy",
		".be", ".befunge", ".bf", ".bi", ".bib", ".bibtex", ".bicep", ".bicepparam",
		".bison", ".blade", ".blade.php", ".bmx", ".boo", ".bpl", ".bqn", ".bro",
		".brs", ".bru", ".bs", ".bsl", ".bst", ".bsv", ".bzl", ".c++-objdump",
		".c++objdump", ".c-objdump", ".cabal", ".caddyfile", ".cairo", ".capnp", ".carbon", ".cbl",
		".cbx", ".ccp", ".cdc", ".cdf", ".cds", ".ceylon", ".cfc", ".cfm",
		".cfml", ".cginc", ".ch", ".chem", ".chpl", ".chs", ".cil", ".circom",
		".cirru", ".cj", ".cjsx", ".cl", ".clar", ".click", ".clp", ".clue",
		".clw", ".cmake", ".cmake.in", ".cmd", ".cmp", ".cnc", ".cob", ".cobol",
		".cocci", ".coffee", ".coffee.md", ".com", ".conll", ".conllu", ".cook", ".coq",
		".cpp-objdump", ".cppobjdump", ".cpy", ".cql", ".cr", ".crc32", ".creole", ".csd",
		".cshtml", ".csl", ".cson", ".csv", ".cue", ".curry", ".cw", ".cxx-objdump",
		".cyp", ".cypher", ".d", ".d-objdump", ".d2", ".darcspatch", ".das", ".dats",
		".db2", ".dcl", ".decls", ".desktop", ".desktop.in", ".dfy", ".dhall", ".di",
		".diff", ".dircolors", ".djs", ".dlm", ".do", ".doh", ".dot", ".dpatch",
		".dsc", ".dsl", ".dsp", ".dtx", ".dwl", ".dyalog", ".dyl", ".dylan",
		".dzn", ".e", ".eam.fs", ".eb", ".ebnf", ".ec", ".ecl", ".eclxml",
		".ecr", ".ect", ".edgeql", ".eh", ".ejs", ".ejs.t", ".el", ".eliom",
		".eliomi", ".elm", ".elv", ".em", ".emacs", ".emacs.desktop", ".emberscript", ".eml",
		".env", ".eps", ".epsi", ".erb", ".erb.deface", ".esdl", ".f", ".f03",
		".f08", ".f77", ".f90", ".f95", ".factor", ".fan", ".fancypack", ".fbs",
		".fcgi", ".fea", ".feature", ".fir", ".fish", ".flex", ".flf", ".flix",
		".flux", ".fnc", ".fnl", ".for", ".forth", ".fp", ".fpp", ".fr",
		".frag", ".frg", ".frt", ".fsh", ".fshader", ".fst", ".fsti", ".fth",
		".ftl", ".ftlh", ".fun", ".fut", ".fx", ".fxh", ".fy", ".g",
		".g4", ".gaml", ".gap", ".gawk", ".gbl", ".gbo", ".gbp", ".gbr",
		".gbs", ".gco", ".gcode", ".gd", ".gdb", ".gdbinit", ".gdnlib", ".gdns",
		".gdshader", ".gdshaderinc", ".ged", ".geo", ".geom", ".gf", ".gi", ".gitignore",
		".gko", ".gleam", ".glf", ".glsl", ".glslf", ".glslv", ".glyphs", ".gmi",
		".gml", ".gms", ".gn", ".gni", ".gnu", ".gnuplot", ".gohtml", ".golo",
		".gotmpl", ".gp", ".gpb", ".gpt", ".grace", ".gradle", ".gradle.kts", ".groovy",
		".grt", ".gs", ".gshader", ".gsp", ".gst", ".gsx", ".gtl", ".gto",
		".gtp", ".gtpl", ".gts", ".gv", ".gvy", ".ha", ".hack", ".haml",
		".haml.deface", ".hats", ".hb", ".heex", ".hhi", ".hlean", ".hlsl", ".hlsli",
		".hocon", ".hoon", ".hqf", ".hql", ".hs", ".hs-boot", ".hsc", ".html.eex",
		".html.tmpl", ".http", ".hurl", ".hx", ".hxml", ".hxsl", ".hy", ".i",
		".i3", ".i7x", ".ical", ".ice", ".iced", ".icl", ".ics", ".idr",
		".ig", ".ihlp", ".ijm", ".ijs", ".ik", ".ily", ".imba", ".ink",
		".ins", ".intr", ".io", ".iol", ".ipf", ".irclog", ".isl", ".iss",
		".iuml", ".j2", ".jac", ".jade", ".jai", ".janet", ".jcl", ".jflex",
		".jinja", ".jinja2", ".jison", ".jisonlex", ".jq", ".json5", ".jsonnet", ".jsp",
		".jst", ".jte", ".just", ".k", ".kak", ".kdl", ".kicad_mod", ".kicad_pcb",
		".kicad_sch", ".kicad_sym", ".kicad_wks", ".kk", ".kql", ".krl", ".ks", ".kv",
		".l", ".lagda", ".langium", ".lark", ".las", ".lasso", ".lasso8", ".lasso9",
		".latte", ".lbx", ".ld", ".lds", ".lean", ".leex", ".leo", ".lex",
		".lfe", ".lgt", ".lhs", ".libsonnet", ".lid", ".lidr", ".liq", ".liquid",
		".lisp", ".litcoffee", ".livecodescript", ".ll", ".logtalk", ".lol", ".lp", ".ls",
		".lsl", ".lslp", ".lsp", ".ltx", ".ly", ".m", ".m2", ".m3",
		".m3u", ".m3u8", ".m4", ".ma", ".mak", ".make", ".makefile", ".mako",
		".man", ".mao", ".marko", ".mask", ".mata", ".matah", ".mathematica", ".matlab",
		".mawk", ".mbox", ".mbt", ".mc", ".mcfunction", ".mch", ".mcr", ".md2",
		".md4", ".md5", ".mdoc", ".me", ".mediawiki", ".mermaid", ".metta", ".mg",
		".minid", ".mint", ".mk", ".mkfile", ".mkii", ".mkiv", ".mkvi", ".ml",
		".ml4", ".mli", ".mligo", ".mlir", ".mll", ".mly", ".mm", ".mmd",
		".mmk", ".mms", ".mo", ".mod", ".mojo", ".monkey", ".monkey2", ".moo",
		".moon", ".move", ".mrc", ".ms", ".msg", ".mss", ".mt", ".mtl",
		".mu", ".mud", ".muf", ".mumps", ".muse", ".mustache", ".myt", ".mzn",
		".n", ".nanorc", ".nas", ".nasl", ".nasm", ".nawk", ".nb", ".nbp",
		".nc", ".ncl", ".ne", ".nearley", ".ned", ".neon", ".nf", ".ni",
		".nim", ".nim.cfg", ".nimble", ".nimrod", ".nims", ".ninja", ".nit", ".nix",
		".njk", ".nl", ".nlogo", ".no", ".nqp", ".nr", ".nsh", ".nsi",
		".nu", ".numpy", ".numpyw", ".numsc", ".ny", ".ob2", ".obj", ".objdump",
		".odin", ".ol", ".omgrofl", ".ooc", ".opa", ".opal", ".orc", ".org",
		".os", ".overpassql", ".ox", ".oxh", ".oxo", ".oxygene", ".oz", ".p",
		".p4", ".p6", ".p6l", ".p6m", ".pact", ".pan", ".parrot", ".pasm",
		".patch", ".pb", ".pbi", ".pbt", ".pbtxt", ".pck", ".pcss", ".pd",
		".pddl", ".pde", ".pep", ".per", ".pfa", ".pgsql", ".phtml", ".pic",
		".pig", ".pike", ".pir", ".pkb", ".pkl", ".pks", ".pl6", ".plantuml",
		".plb", ".plot", ".pls", ".plsql", ".plt", ".pm6", ".pml", ".pmod",
		".po", ".pod", ".pod6", ".podsl", ".pogo", ".polar", ".pony", ".por",
		".postcss", ".pot", ".pov", ".pprx", ".praat", ".prg", ".pri", ".prisma",
		".pro", ".prolog", ".prw", ".ps", ".psc", ".pub", ".pug", ".puml",
		".purs", ".pwn", ".pxd", ".pxi", ".pytb", ".pyx", ".q", ".qasm",
		".qbs", ".qc", ".ql", ".qll", ".qml", ".qs", ".r", ".r2",
		".r3", ".raku", ".rakumod", ".rascript", ".raw", ".razor", ".rbbas", ".rbfrm",
		".rbmnu", ".rbres", ".rbtbar", ".rbuistate", ".rchit", ".rd", ".rdoc", ".re",
		".reb", ".rebol", ".red", ".reds", ".regex", ".regexp", ".rego", ".rei",
		".religo", ".res", ".resi", ".resource", ".rest", ".rest.txt", ".rex", ".rexx",
		".rhtml", ".ring", ".rkt", ".rktd", ".rktl", ".rl", ".rmiss", ".rnh",
		".rno", ".rnw", ".robot", ".roc", ".roff", ".ron", ".rpgle", ".rpy",
		".rq", ".rsc", ".rsh", ".rst", ".rst.txt", ".rsx", ".rtf", ".s",
		".sage", ".sagews", ".sail", ".sas", ".sass", ".sats", ".scad", ".scaml",
		".scd", ".sce", ".scenic", ".sci", ".scm", ".sco", ".scpt", ".scrbl",
		".sdc", ".sed", ".self", ".service", ".sexp", ".sha1", ".sha2", ".sha224",
		".sha256", ".sha256sum", ".sha3", ".sha384", ".sha512", ".shader", ".shen", ".sieve",
		".sig", ".sj", ".sl", ".slang", ".sld", ".slim", ".slint", ".sln",
		".sma", ".smali", ".smithy", ".smk", ".sml", ".smt", ".smt2", ".snakefile",
		".snip", ".snippet", ".snippets", ".sol", ".soy", ".sp", ".sparql", ".spc",
		".spec", ".spin", ".sps", ".sqf", ".sqlrpgle", ".sra", ".srt", ".sru",
		".srv", ".srw", ".ss", ".sss", ".st", ".stan", ".star", ".sthlp",
		".stl", ".ston", ".story", ".sty", ".styl", ".surql", ".sv", ".svg",
		".svh", ".sw", ".tact", ".tag", ".talon", ".tcl", ".tcl.in", ".te",
		".tea", ".templ", ".tesc", ".tese", ".tex", ".texi", ".texinfo", ".textgrid",
		".textile", ".textproto", ".thrift", ".thy", ".tl", ".tla", ".tlv", ".tm",
		".tmac", ".tmdl", ".tmpl", ".toc", ".toit", ".toml", ".toml.example", ".tpb",
		".tpl", ".tps", ".tres", ".trg", ".tscn", ".tsp", ".tst", ".tsv",
		".tsx", ".ttl", ".tu", ".twig", ".txi", ".txl", ".txt", ".txtpb",
		".typ", ".udo", ".uplc", ".ur", ".urs", ".v", ".vala", ".vapi",
		".vark", ".vba", ".vbs", ".vcf", ".vcl", ".vdf", ".veo", ".vert",
		".vh", ".vhd", ".vhdl", ".vhf", ".vhi", ".vho", ".vhs", ".vht",
		".vhw", ".vim", ".vimrc", ".vmb", ".volt", ".vrx", ".vs", ".vsh",
		".vshader", ".vtl", ".vto", ".vtt", ".vue", ".vw", ".vy", ".w",
		".wast", ".wat", ".wdl", ".webidl", ".weechatlog", ".wgsl", ".whiley", ".wiki",
		".wikitext", ".wit", ".wl", ".wlk", ".wls", ".wlt", ".workflow", ".wren",
		".ws", ".x", ".x10", ".x68", ".xdc", ".xi", ".xm", ".xojo_code",
		".xojo_menu", ".xojo_report", ".xojo_script", ".xojo_toolbar", ".xojo_window", ".xq", ".xql", ".xqm",
		".xquery", ".xqy", ".xsh", ".xtend", ".xzap", ".y", ".yacc", ".yang",
		".yap", ".yar", ".yara", ".yasnippet", ".yul", ".yy", ".z3", ".zap",
		".zeek", ".zep", ".zig", ".zig.zon", ".zil", ".zimpl", ".zmodel", ".zmpl",
		".zone", ".zpl", ".zs":
		return "text", true
	case ".cts", ".mts", ".ts":
		return "typescript", true
	case ".bas", ".ctl", ".dsr", ".frm", ".vb", ".vbhtml":
		return "vb", true
	case ".adml", ".admx", ".ant", ".axaml", ".axml", ".brd", ".builds", ".ccproj",
		".ccxml", ".clixml", ".cproject", ".cscfg", ".csdef", ".csproj", ".ct", ".dae",
		".depproj", ".dita", ".ditamap", ".ditaval", ".dll.config", ".dotsettings", ".filters", ".fsproj",
		".fxml", ".glade", ".gmx", ".gpx", ".grxml", ".hzp", ".icls", ".iml",
		".ivy", ".jelly", ".jsproj", ".kid", ".kml", ".launch", ".lvclass", ".lvlib",
		".lvproj", ".mdpolicy", ".mjml", ".mpl", ".mps", ".msd", ".mxml", ".natvis",
		".ndproj", ".nproj", ".nuspec", ".odd", ".osm", ".owl", ".pkgproj", ".plist",
		".proj", ".props", ".ps1xml", ".psc1", ".pt", ".pubxml", ".qhelp", ".rdf",
		".resx", ".rss", ".sch", ".scxml", ".sfproj", ".shproj", ".slnx", ".srdf",
		".storyboard", ".sttheme", ".sublime-snippet", ".targets", ".tmcommand", ".tml", ".tmlanguage", ".tmpreferences",
		".tmsnippet", ".tmtheme", ".ui", ".urdf", ".ux", ".vbproj", ".vcxproj", ".vsixmanifest",
		".vssettings", ".vstemplate", ".vxml", ".wixproj", ".wsdl", ".wsf", ".wxi", ".wxl",
		".wxs", ".x3d", ".xacro", ".xaml", ".xib", ".xlf", ".xliff", ".xmi",
		".xml", ".xml.dist", ".xmp", ".xpl", ".xproc", ".xproj", ".xsd", ".xsl",
		".xslt", ".xsp-config", ".xsp.metadata", ".xspec", ".xul", ".zcml":
		return "xml", true
	case ".anim", ".asset", ".cwl", ".ksy", ".lkml", ".lookml", ".mat", ".meta",
		".mir", ".prefab", ".raml", ".reek", ".rviz", ".sfd", ".sls", ".sublime-syntax",
		".syntax", ".unity", ".yaml", ".yaml-tmlanguage", ".yaml.sed", ".yml", ".yml.mysql":
		return "yaml", true
	}
	return "", false
}

// modeByInterpreter maps a shebang interpreter name to an editor mode.
func modeByInterpreter(name string) (string, bool) {
	switch name {
	case "bb":
		return "clojure", true
	case "asy", "dtrace", "tcc":
		return "cpp", true
	case "dart":
		return "dart", true
	case "elixir":
		return "elixir", true
	case "escript":
		return "erlang", true
	case "chakra", "d8", "gjs", "js", "node", "nodejs", "qjs", "rhino",
		"v8", "v8-shell":
		return "javascript", true
	case "julia":
		return "julia", true
	case "luajit", "luau", "tl":
		return "lua", true
	case "instantfpc":
		return "pascal", true
	case "cperl":
		return "perl", true
	case "php":
		return "php", true
	case "pwsh":
		return "powershell", true
	case "py", "pypy", "pypy3", "python", "python2", "python3", "uv":
		return "python", true
	case "jruby", "macruby", "rake", "rbx", "ruby":
		return "ruby", true
	case "rust-script":
		return "rust", true
	case "scala":
		return "scala", true
	case "ash", "bash", "csh", "dash", "ksh", "mksh", "nu", "openrc-run",
		"pdksh", "rc", "sh", "tcsh", "zsh":
		return "shell", true
	case "bun", "deno", "ts-node", "tsx":
		return "typescript", true
	case "cwl-runner":
		return "yaml", true
	}
	return "", false
}
