//go:build android && cgo

package main

/*
#include <jni.h>
static inline jsize length(JNIEnv *env, jbyteArray a) {
 return a == NULL ? -1 : (*env)->GetArrayLength(env,a);
}
static inline int copyIn(JNIEnv *env, jbyteArray a, jsize n, jbyte *out) {
 (*env)->GetByteArrayRegion(env,a,0,n,out);
 return !(*env)->ExceptionCheck(env);
}
static inline jbyteArray copyOut(JNIEnv *env, const jbyte *src, jsize n) {
 jbyteArray a = (*env)->NewByteArray(env,n);
 if (a) (*env)->SetByteArrayRegion(env,a,0,n,src);
 return a;
}
*/
import "C"

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

func readInput(env *C.JNIEnv, a C.jbyteArray, max int) []byte {
	n := C.length(env, a)
	if n <= 0 || int(n) > max {
		return nil
	}
	b := make([]byte, n)
	if C.copyIn(env, a, n, (*C.jbyte)(unsafe.Pointer(&b[0]))) == 0 {
		return nil
	}
	return b
}

func privateHome(path string) bool {
	// Accept only Context.getNoBackupFilesDir() for the current Android app.
	if filepath.Base(path) != "no_backup" || filepath.Base(filepath.Dir(path)) != "app.gameharbor.mobile" {
		return false
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return false
	}
	stat, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && fi.Mode().Perm()&0002 == 0
}

//export Java_app_gameharbor_mobile_Community_exchange
func Java_app_gameharbor_mobile_Community_exchange(env *C.JNIEnv, _ C.jclass, home C.jbyteArray, request C.jbyteArray) C.jbyteArray {
	// JNI environment and local references are valid only on the calling thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	path := string(readInput(env, home, 4096))
	var out []byte
	if !privateHome(path) {
		out = failure("Private community storage unavailable.")
	} else {
		out = phone.exchange(path, readInput(env, request, maxRequest))
	}
	return C.copyOut(env, (*C.jbyte)(unsafe.Pointer(&out[0])), C.jsize(len(out)))
}

//export Java_app_gameharbor_mobile_Community_closeClient
func Java_app_gameharbor_mobile_Community_closeClient(env *C.JNIEnv, cls C.jclass) {
	phone.close()
}
