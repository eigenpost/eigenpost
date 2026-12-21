#!/bin/sh
# Auth, the admin app, the webmail and setup never import each other, so each is a service of its own: Go
# under auth/, admin/, webmail/ and installer/ may import core/, never one another; core/ imports none of
# them. backend/, the tools and the test that runs them all, may import anything. The same holds for the
# TypeScript under admin/src, webmail/src, installer/src and core/packages. `make lint` and CI run this.
set -eu
cd "$(dirname "$0")/.."
module=$(go list -m)

# Every package's own imports, its tests' included, with and without the tags some tests build under.
# Checking direct imports is enough: if no package crosses, nothing can cross through another.
go_imports() {
	for tags in '' 'integration,provider'; do
		go list -tags "$tags" -f '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' \
			./core/... ./auth/... ./webmail/... ./admin/... ./installer/server/...
	done
}

# One side per path: core, auth, webmail, admin, installer, backend, or other (the standard library, dependencies).
side='function side(p) {
	if (index(p, m "/") != 1) return "other"
	split(substr(p, length(m) + 2), part, "/")
	return part[1]
}
function allowed(from, to) {
	if (to == "other" || to == from || to == "core") return 1
	return 0
}'

crossings=$(go_imports | awk -v m="$module" "$side"'
{
	from = side($1)
	for (i = 2; i <= NF; i++) {
		to = side($i)
		if (!allowed(from, to)) print $1 " imports " $i
	}
}' | sort -u)

# TypeScript: where each relative import lands, and imports of another app by its package name.
ts_crossings=$(
	for dir in admin/src webmail/src installer/src core/packages; do
		grep -rEo --include='*.ts' --include='*.tsx' \
			"(from|import)[[:space:]]*\(?[[:space:]]*['\"][^'\"]+['\"]" "$dir" || true
	done | awk -F: '{
		spec = $0
		sub(/^[^:]*:/, "", spec)
		sub(/^[^'"'"'"]*['"'"'"]/, "", spec)
		sub(/['"'"'"].*$/, "", spec)
		file = $1
		sub(/\/[^\/]*$/, "", file)
		if (spec ~ /^\./) print $1 "\t" file "/" spec
		else if (spec ~ /^(webmail|admin|installer)(\/|$)/) print $1 "\t" spec "/BARE"
	}' | while IFS="$(printf '\t')" read -r file target; do
		case $target in
		*/BARE) to=${target%%/*} ;;
		*) to=$(realpath -m --relative-to=. "$target" | cut -d/ -f1) ;;
		esac
		from=$(echo "$file" | cut -d/ -f1)
		case $to in
		"$from") ;;
		webmail | admin | installer) echo "$file imports ${target%/BARE}" ;;
		esac
	done | sort -u
)

if [ -n "$crossings$ts_crossings" ]; then
	echo "Imports across auth, the admin app, the webmail and setup (each may import only itself and core/):"
	[ -z "$crossings" ] || echo "$crossings"
	[ -z "$ts_crossings" ] || echo "$ts_crossings"
	exit 1
fi
