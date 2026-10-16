package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// FFmpeg服务
type FFmpegTranscoder struct {
	// FFmpeg服务持有一个对象存储的接口抽象，用来读取视频和存储视频
	// 使用的时候主函数插线
	store domain.ObjectStorage
	bin   string
}

// 封面服务，下载源视频 -> 截第一帧 JPEG -> 回传对象存储
type FFmpegCoverGenerator struct {
	// 持有的东西和FFmpeg服务一样，其实就是FFmpeg服务
	store domain.ObjectStorage
	bin   string
}

func NewFFmpegTranscoder(store domain.ObjectStorage, bin string) *FFmpegTranscoder {
	if bin == "" {
		bin = "ffmpeg"
	}
	return &FFmpegTranscoder{store: store, bin: bin}
}

func NewFFmpegCoverGenerator(store domain.ObjectStorage, bin string) *FFmpegCoverGenerator {
	if bin == "" {
		bin = "ffmpeg"
	}
	return &FFmpegCoverGenerator{store: store, bin: bin}
}

// 截掉原始上传key的尾部，加上需要的尾部拿来当转码产物的key，这样比较统一
func renditionKeyFor(sourceKey string) string {
	return strings.TrimSuffix(sourceKey, "/source") + "/rendition.mp4"
}

// 封面的key同理
func coverKeyFor(sourceKey string) string {
	return strings.TrimSuffix(sourceKey, "/source") + "/cover.jpg"
}

// 封装一个下载源视频的函数，只在内部使用
// FFmpeg 不能直接读取 S3 对象存储里的网络流，它通常需要一个本地文件路径
// 流程：S3 对象 → 本地临时文件 → ffmpeg 处理 → 回传 S3
// 这里有一个特殊的地方，参数中传入了一个函数，在合适的地方调用它
// 在这里就是生成临时文件后把临时文件的路径交给它处理，所以需要传入一个调用FFmpeg转码的函数
func withDownloadedObject(ctx context.Context, store domain.ObjectStorage, key string, fn func(localPath string) error) error {
	rc, err := store.GetObject(ctx, key)
	if err != nil {
		return fmt.Errorf("下载文件 %s: %w", key, err)
	}
	// 调用方使用完毕记得关掉读取流
	defer rc.Close()
	// 在系统默认目录创建一个临时文件，minitube-src-*的*会被替换为随机字符串避免重名
	tmp, err := os.CreateTemp("", "minitube-src-*.mp4")
	if err != nil {
		return fmt.Errorf("创建临时文件: %w", err)
	}
	// 返回这个临时文件的“完整路径”，已经包含文件名，退出时清理临时文件
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	// 从读取流中复制内容到临时文件中
	if _, err := io.Copy(tmp, rc); err != nil {
		tmp.Close()
		return fmt.Errorf("将内容复制到临时文件上: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件: %w", err)
	}
	// 把临时文件的完整路径交给回调函数处理
	// 注意，这个回调函数执行完成之后才会执行上面的defer
	// 也就是当FFmepg使用完临时文件后它才会被清理掉
	return fn(tmpPath)
}

// 封装一个上传视频的函数，只在内部使用
// 这里有一个取舍，封面和转码后的视频回传都需要使用这个函数
// 但是视频属于大文件，失败概率会很高，如果正经用也是需要分片回传的
// 学习的时候直接PutObject就行
func uploadFile(ctx context.Context, store domain.ObjectStorage, localPath, objectKey, contentType string) error {
	f, err := os.Open(filepath.Clean(localPath))
	if err != nil {
		return fmt.Errorf("打开文件: %w", err)
	}
	defer f.Close()
	if err := store.PutObject(ctx, objectKey, contentType, f); err != nil {
		return fmt.Errorf("上传文件: %w", err)
	}
	return nil
}

// 实现转码接口
func (t *FFmpegTranscoder) Transcode(ctx context.Context, sourceKey string) (string, error) {
	// 生成一个转码产物Key
	renditionKey := renditionKeyFor(sourceKey)
	// 下载源视频
	// 调用封装好的下载视频函数，并且传入回调函数
	// 这里直接原地定义函数传进去，它里面会执行FFmpeg的一些命令实现粗糙转码
	// 别传错key了，这里要下载源视频，所以传的是sourceKey
	err := withDownloadedObject(ctx, t.store, sourceKey, func(localPath string) error {
		// 从临时文件完整路径再拼一个".rendition.mp4"的尾巴,得到类似/tmp/minitube-src-123456.mp4.rendition.mp4的东西
		// 它也是合法的,操作系统只看最后一个后缀,所以它可以是一个mp4文件
		// 这是由 minitube-src-123456.mp4 产生的 rendition 输出文件, FFmpeg处理过程中需要再产生一个中间产物, 就是它, 也是会被回传到存储中的对象
		// 本地 localPath 会被 withDownloadedObject 删除, 即存源视频的临时文件由工具函数删除
		// 本地 outPath 会被这里的 defer os.Remove(outPath) 删除, 即存最终转码产物的临时文件会被回调函数删除
		outPath := localPath + ".rendition.mp4"
		defer os.Remove(outPath)
		// exec.CommandContext相当在终端中执行你指定的命令, 就在这里使用了FFmpeg
		// -c copy：只重封装不改码流；+faststart 把 moov 挪到文件头，浏览器可边下边播
		cmd := exec.CommandContext(ctx, t.bin,
			"-y", "-i", localPath, "-c", "copy", "-movflags", "+faststart", outPath)
		// 拿回终端的输出,做点处理啊日志啊之类的
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("ffmpeg remux: %w: %s", err, output)
		}
		// 处理完成后调用封装好的函数回传对象存储
		return uploadFile(ctx, t.store, outPath, renditionKey, "video/mp4")
	})
	if err != nil {
		return "", err
	}
	return renditionKey, nil
}

// 实现封面生成接口
func (g *FFmpegCoverGenerator) Generate(ctx context.Context, sourceKey string) (string, error) {
	coverKey := coverKeyFor(sourceKey)
	err := withDownloadedObject(ctx, g.store, sourceKey, func(srcPath string) error {
		outPath := srcPath + ".cover.jpg"
		defer os.Remove(outPath)
		// 取第一帧而不是 -ss 1：不挑视频时长，短视频也不会输出空文件。
		// scale=640:-2：宽度 640，高度自动且保持偶数（编码器友好）。
		cmd := exec.CommandContext(ctx, g.bin,
			"-y", "-i", srcPath, "-frames:v", "1", "-vf", "scale=640:-2", outPath)
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("ffmpeg cover frame: %w: %s", err, output)
		}
		return uploadFile(ctx, g.store, outPath, coverKey, "image/jpeg")
	})
	if err != nil {
		return "", err
	}
	return coverKey, nil
}
