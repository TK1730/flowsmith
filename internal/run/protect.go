package run

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/TK1730/flowsmith/internal/spec"
)

// 次に動くエージェントや、人のターミナルでの Git の動きを変えられる場所。
// 実装の中身ではないので、レビューの前に、変わったその場で人に見せる。
var protectedDirs = []string{".flowsmith", ".claude", ".agents/skills"}

// watch は、守る場所の今の中身を覚える。前に人の答えを待って止まっていれば、そのときに覚えた中身を使い続ける。
func (e *engine) watch(ctx context.Context) error {
	if e.record.Watched != nil {
		return nil
	}
	var err error
	e.record.Watched, err = e.protected(ctx)
	return err
}

// touched は、watch のあとに守る場所が変わっていれば、認めるかを人に聞く。
// 人が認めなければ、もとに戻させる指摘を返す。
func (e *engine) touched(ctx context.Context, unit string) ([]issue, error) {
	before := e.record.Watched
	if before == nil {
		return nil, nil
	}
	after, err := e.protected(ctx)
	if err != nil {
		return nil, err
	}
	list := changes(before, after)
	if list == "" {
		e.record.Watched = nil
		return nil, nil
	}
	comment, err := e.approver.Approve(ctx, "\nエージェントが動いている間に、次に動くエージェントや Git の動きを変えられる場所が変わりました。\n"+
		list+"\n作業ツリー: "+e.work.Dir+"\nこの変更を認めますか")
	switch {
	case errors.Is(err, ErrNoAnswer):
		return nil, e.stop("守っている場所の変更を、人が見る必要があります\n%s", strings.TrimRight(list, "\n"))
	case err != nil:
		return nil, err
	case comment == "":
		e.record.Watched = nil
		return nil, nil
	}
	return []issue{{Behavior: behaviorOf(unit), Text: "変えてはいけない場所を変えた。人の答え: " + comment + "\n\n" + list}}, nil
}

func changes(before, after map[string]string) string {
	var list strings.Builder
	names := maps.Clone(before)
	maps.Copy(names, after)
	for _, name := range sortedKeys(names) {
		old, existed := before[name]
		now, exists := after[name]
		switch {
		case !existed:
			fmt.Fprintf(&list, "  - 足した: %s\n", name)
		case !exists:
			fmt.Fprintf(&list, "  - 消した: %s\n", name)
		case old != now:
			fmt.Fprintf(&list, "  - 変えた: %s\n", name)
		}
	}
	return list.String()
}

// protected は、守る場所にあるものの、名前と中身のハッシュを返す。
// .gitignore に当たる .claude/settings.local.json なども見るので、Git の差分ではなくファイルを読む。
func (e *engine) protected(ctx context.Context) (map[string]string, error) {
	found := map[string]string{}
	dirs := slices.Clone(protectedDirs)
	for _, dir := range []string{e.config.Flows, e.config.Workers} {
		if filepath.IsLocal(filepath.FromSlash(dir)) {
			dirs = append(dirs, path.Clean(filepath.ToSlash(dir)))
		}
	}
	for _, dir := range dirs {
		err := hashFiles(filepath.Join(e.work.Dir, filepath.FromSlash(dir)), func(rel string) string {
			file := path.Join(dir, rel)
			// 計画と進み具合は、guard が別に確かめる。
			if file == e.planFile || file == e.progressFile || e.plan.AllowsSettingChange(file) {
				return ""
			}
			return file
		}, found)
		if err != nil {
			return nil, err
		}
	}

	common, err := e.work.CommonDir(ctx)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"hooks", "info"} {
		err := hashFiles(filepath.Join(common, dir), func(rel string) string {
			return "Git の " + path.Join(dir, rel)
		}, found)
		if err != nil {
			return nil, err
		}
	}
	config, err := e.work.LocalConfig(ctx)
	if err != nil {
		return nil, err
	}
	for key, value := range config {
		// git push -u や gh がふだん書くもので、コマンドは動かせない。
		if strings.HasPrefix(key, "branch.") || strings.HasSuffix(key, ".gh-resolved") {
			continue
		}
		found["Git の設定 "+key] = spec.Hash([]byte(value))
	}
	return found, nil
}

// hashFiles は、root の下のファイルのハッシュを found に足す。name が空を返したファイルは飛ばす。
// リンクはたどらず、リンク先の場所を中身とみなす。
func hashFiles(root string, name func(rel string) string, found map[string]string) error {
	return filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		key := name(filepath.ToSlash(rel))
		if key == "" {
			return nil
		}
		var text []byte
		if entry.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(file)
			if err != nil {
				return err
			}
			text = []byte("link:" + target)
		} else if text, err = os.ReadFile(file); err != nil { //nolint:gosec // 守る場所の下にあるファイル
			return err
		}
		found[key] = spec.Hash(text)
		return nil
	})
}
