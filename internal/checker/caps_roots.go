package checker

import (
	"strings"
	"sync"
)

// The roots of the standard library (docs/capabilities.md): for each
// package, its functions that acquire a capability by name, and every
// @builtin and extern "c" it declares that acquires none.
// TestStdRootsClassified fails on a native of std that the table does
// not list, and on an entry that names nothing, so a new builtin or C
// function is classified when it is added.
//
// A listed function's set is the table's, and what it calls is not
// followed: sqlite.open and sqlite.open_memory both call
// sqlite3_open_v2, and only the first names a file. The library's own
// unsafe blocks and C declarations are never charged as ffi or unsafe.
//
// Using a handle that was handed over is free: File.read,
// Conn.write, Child.kill. So are print, the standard streams, os.args,
// os.exit, os.pid, the monotonic time.now, time.sleep, spawn and
// channels. Names are a function's name, or its type's and its name
// for a method or an associated function.
//
// The trust store that OpenSSL finds by itself (SSL_CTX_set_default_verify_paths,
// X509_STORE_set_default_paths) is the system's and named by no
// caller; the files of a tls.Config are named by the caller, and are fs.
var stdRoots = map[string]map[Cap]string{
	"arena": {
		0: `Arena.make raw_new raw_release raw_reset raw_used
			raw_with_capacity`,
	},
	"atomic": {
		0: `compare_swap fence fetch_add load store swap`,
	},
	"audio": {
		// A sound device is the system's, named by ALSA, CoreAudio or
		// AAudio, not a file of the program's, as gpu's devices are; no
		// capability covers a microphone yet (docs/audio.md).
		0: `AAudioStreamBuilder_delete AAudioStreamBuilder_openStream
			AAudioStreamBuilder_setChannelCount
			AAudioStreamBuilder_setDataCallback
			AAudioStreamBuilder_setDirection
			AAudioStreamBuilder_setErrorCallback
			AAudioStreamBuilder_setFormat
			AAudioStreamBuilder_setFramesPerDataCallback
			AAudioStreamBuilder_setPerformanceMode
			AAudioStreamBuilder_setSampleRate
			AAudioStreamBuilder_setSharingMode AAudioStream_close
			AAudioStream_getState AAudioStream_requestStart
			AAudioStream_requestStop AAudioStream_waitForStateChange
			AAudio_convertResultToText AAudio_createStreamBuilder
			AudioComponentFindNext AudioComponentInstanceDispose
			AudioComponentInstanceNew AudioOutputUnitStart
			AudioOutputUnitStop AudioUnitInitialize AudioUnitSetProperty
			AudioUnitUninitialize calloc free pthread_create pthread_detach
			pthread_join pthread_self pthread_setschedparam
			sched_get_priority_max sched_getscheduler snd_pcm_close
			snd_pcm_drop snd_pcm_open snd_pcm_readi snd_pcm_recover
			snd_pcm_set_params snd_pcm_writei snd_strerror usleep`,
	},
	"bytes": {
		0: `common_prefix equal from_string index_of to_string`,
	},
	"crypto/pkey": {
		// OpenSSL draws its own randomness inside these: a key, an
		// ECDSA signature's nonce or RSA's blinding, OAEP's padding.
		// i2d_PKCS8PrivateKey_bio draws an encrypted key's salt and IV
		// only when it is given a cipher, which private_encrypted_der
		// alone does: it is charged here, and the C function is not.
		CapRandom: `EVP_DigestSign EVP_PKEY_encrypt EVP_PKEY_keygen
			Key.private_encrypted_der`,
		// BIO_ctrl asks a memory BIO how much it holds, and is 0 only
		// because the BIOs std makes are memory ones (BIO_s_mem,
		// BIO_new_mem_buf): on a file or a socket BIO some of its
		// commands open a file or act on a descriptor
		// (BIO_C_SET_FILENAME), so declaring BIO_s_file or BIO_s_socket
		// asks this 0 again (asm, #1984). EVP_PKEY2PKCS8,
		// i2d_PKCS8_PRIV_KEY_INFO and PKCS8_PRIV_KEY_INFO_free encode a
		// key and free the structure; OPENSSL_cleanse zeroes memory
		// (#1901): none reaches the world outside.
		0: `BIO_ctrl BIO_free BIO_new BIO_new_mem_buf BIO_read BIO_s_mem CRYPTO_free
			CRYPTO_malloc ERR_clear_error ERR_error_string_n ERR_get_error
			EVP_PKEY2PKCS8 OPENSSL_cleanse PKCS8_PRIV_KEY_INFO_free
			i2d_PKCS8_PRIV_KEY_INFO
			EVP_DigestSignInit EVP_DigestVerify
			EVP_DigestVerifyInit EVP_MD_CTX_free EVP_MD_CTX_new
			EVP_PKEY_CTX_ctrl EVP_PKEY_CTX_free EVP_PKEY_CTX_new
			EVP_PKEY_CTX_new_id EVP_PKEY_CTX_set0_rsa_oaep_label
			EVP_PKEY_check EVP_PKEY_decrypt EVP_PKEY_decrypt_init
			EVP_PKEY_derive EVP_PKEY_derive_init EVP_PKEY_derive_set_peer
			EVP_PKEY_encrypt_init EVP_PKEY_free
			EVP_PKEY_get1_encoded_public_key
			EVP_PKEY_keygen_init EVP_PKEY_up_ref EVP_aes_256_cbc
			EVP_get_digestbyname d2i_AutoPrivateKey d2i_PKCS8PrivateKey_bio
			d2i_PUBKEY free i2d_PUBKEY malloc memcpy i2d_PKCS8PrivateKey_bio`,
	},
	"crypto/rand": {
		CapRandom: `bytes`,
	},
	"crypto/subtle": {
		0: `barrier mask_of wipe wipe_bytes wipe_list wipe_string`,
	},
	"crypto/tls": {
		// The handshake draws OpenSSL's randomness, the hellos' randoms
		// and the key shares, and a read or a write may run it: a
		// server's accepted connection shakes hands at its first. A key
		// update derives its keys and draws none.
		CapRandom: `SSL_do_handshake SSL_read SSL_write`,
		CapFS: `SSL_CTX_load_verify_locations SSL_CTX_use_certificate_chain_file
			SSL_CTX_use_PrivateKey_file`,
		0: `ASN1_STRING_get0_data ASN1_STRING_length ASN1_TIME_to_tm
			BIO_ctrl_pending BIO_free BIO_new BIO_read BIO_s_mem BIO_write
			CertCloseStore CertEnumCertificatesInStore CertOpenSystemStoreA
			ERR_clear_error ERR_error_string_n ERR_get_error
			GENERAL_NAMES_free GENERAL_NAME_get0_value OPENSSL_sk_num
			OPENSSL_sk_value SSL_CIPHER_get_name SSL_CTX_check_private_key
			SSL_CTX_ctrl SSL_CTX_free SSL_CTX_get_cert_store SSL_CTX_get_security_level SSL_CTX_new
			SSL_CTX_set_alpn_protos SSL_CTX_set_alpn_select_cb
			SSL_CTX_set_default_verify_paths SSL_CTX_set_options SSL_CTX_set_security_level
			SSL_CTX_set_session_id_context SSL_CTX_set_verify SSL_ctrl
			SSL_free SSL_get0_alpn_selected SSL_get0_param
			SSL_get1_peer_certificate SSL_get_current_cipher SSL_get_error
			SSL_get_verify_result SSL_get_version SSL_group_to_name SSL_new
			SSL_select_next_proto
			SSL_set_accept_state SSL_set_bio SSL_set_connect_state
			SSL_shutdown TLS_client_method
			TLS_server_method X509_NAME_print_ex X509_STORE_add_cert
			X509_VERIFY_PARAM_set1_host X509_VERIFY_PARAM_set1_ip_asc
			X509_VERIFY_PARAM_set_hostflags X509_free X509_get0_notAfter
			X509_get0_notBefore X509_get_ext_d2i X509_get_issuer_name
			X509_get_subject_name X509_verify_cert_error_string d2i_X509
			free malloc strlen X509_VERIFY_PARAM_set_time SSL_key_update`,
	},
	"crypto/x509": {
		// OpenSSL draws an ECDSA or RSA-PSS signature's nonce itself.
		CapRandom: `X509_REQ_sign X509_sign`,
		0: `ASN1_OCTET_STRING_free ASN1_OCTET_STRING_new
			ASN1_OCTET_STRING_set ASN1_STRING_get0_data ASN1_STRING_length
			ASN1_STRING_set ASN1_STRING_to_UTF8 ASN1_STRING_type
			ASN1_TIME_set ASN1_TIME_to_tm BIO_free BIO_new BIO_read
			BIO_s_mem CRYPTO_free CertCloseStore CertEnumCertificatesInStore
			CertOpenSystemStoreA ERR_clear_error EVP_PKEY_free
			EVP_get_digestbyname GENERAL_NAMES_free GENERAL_NAME_get0_value
			OBJ_nid2ln OBJ_nid2sn OBJ_obj2nid OBJ_obj2txt OPENSSL_sk_free
			OPENSSL_sk_new_null OPENSSL_sk_num OPENSSL_sk_push
			OPENSSL_sk_value X509V3_get_d2i X509_EXTENSION_create_by_NID
			X509_EXTENSION_free X509_NAME_ENTRY_get_data
			X509_NAME_ENTRY_get_object X509_NAME_add_entry_by_txt
			X509_NAME_entry_count X509_NAME_free X509_NAME_get_entry
			X509_NAME_new X509_NAME_print_ex X509_REQ_add_extensions
			X509_REQ_free X509_REQ_get_extensions X509_REQ_get_pubkey
			X509_REQ_get_subject_name X509_REQ_new X509_REQ_set_pubkey
			X509_REQ_set_subject_name X509_REQ_set_version
			X509_REQ_verify X509_STORE_CTX_free X509_STORE_CTX_get0_param
			X509_STORE_CTX_get_error X509_STORE_CTX_init X509_STORE_CTX_new
			X509_STORE_add_cert X509_STORE_free X509_STORE_new
			X509_STORE_set_default_paths X509_VERIFY_PARAM_set1_host
			X509_VERIFY_PARAM_set1_ip X509_VERIFY_PARAM_set_flags
			X509_VERIFY_PARAM_set_hostflags X509_VERIFY_PARAM_set_purpose
			X509_VERIFY_PARAM_set_auth_level X509_VERIFY_PARAM_set_time X509_add_ext X509_check_host X509_check_ip X509_free
			X509_get0_authority_key_id X509_get0_notAfter
			X509_get0_notBefore X509_get0_serialNumber
			X509_get0_subject_key_id X509_get_X509_PUBKEY X509_get_ext_d2i
			X509_get_extended_key_usage X509_get_extension_flags
			X509_get_issuer_name X509_get_key_usage X509_get_pathlen
			X509_get_serialNumber X509_get_signature_nid
			X509_get_subject_name X509_get_version X509_getm_notAfter
			X509_getm_notBefore X509_new X509_set_issuer_name
			X509_set_pubkey X509_set_subject_name X509_set_version
			X509_verify_cert X509_verify_cert_error_string d2i_X509
			d2i_X509_REQ free i2d_X509 i2d_X509_PUBKEY i2d_X509_REQ malloc`,
	},
	"database/sqlite": {
		CapFS: `open open_with`,
		// open_memory opens through open_with, by no name.
		0: `open_memory sqlite3_bind_blob sqlite3_bind_double sqlite3_bind_int64
			sqlite3_bind_null sqlite3_bind_parameter_count
			sqlite3_bind_parameter_index sqlite3_bind_text
			sqlite3_bind_zeroblob sqlite3_busy_timeout sqlite3_changes
			sqlite3_clear_bindings sqlite3_close_v2 sqlite3_column_blob
			sqlite3_column_bytes sqlite3_column_count sqlite3_column_double sqlite3_complete
			sqlite3_column_int64 sqlite3_column_name sqlite3_column_text
			sqlite3_column_type sqlite3_errmsg sqlite3_errstr
			sqlite3_extended_errcode sqlite3_extended_result_codes
			sqlite3_finalize sqlite3_last_insert_rowid sqlite3_libversion
			sqlite3_open_v2 sqlite3_prepare_v2 sqlite3_progress_handler
			sqlite3_reset sqlite3_step`,
	},
	"dom": {
		// Through std/js's global, which is charged ffi. path_to reads
		// the two nodes it is given, which came through it too.
		0: `next_frame path_to`,
	},
	"internal/ids": {
		0: `next`,
	},
	"internal/strbuf": {
		0: `end free grew`,
	},
	"encoding/binary": {
		0: `get_u16_be get_u16_le get_u32_be get_u32_le get_u64_be
			get_u64_le push_u16_be push_u16_le push_u32_be push_u32_le
			push_u64_be push_u64_le put_u16_be put_u16_le put_u32_be
			put_u32_le put_u64_be put_u64_le u16_be u16_le u32_be u32_le
			u64_be u64_le`,
	},
	"ffi": {
		// c_strdup's copy is memory C owns, which names nothing.
		0: `address as_ptr as_void c_strdup calloc cstring.ptr
			from_cstring from_raw handle_get handle_put handle_take
			into_raw memmove ptr_at string_data string_from to_cstring
			type_key`,
	},
	"gpu": {
		// Opening a device names no file and no address: the loader's
		// drivers are the system's, as tls's default trust store is.
		// dladdr and dlopen only keep the driver the loader opened
		// loaded (keep_linux.dx): its path is dladdr's, and
		// RTLD_NOLOAD opens nothing that is not loaded already.
		0: `Device.run barrier fast_div fast_exp fast_log fast_sqrt group_index local_index atomic_add atomic_and atomic_exchange atomic_load
			atomic_max atomic_min atomic_or atomic_store atomic_sub atomic_xor
			calloc dladdr dlopen free memcpy memset size_of vkAllocateCommandBuffers
			vkAllocateDescriptorSets vkAllocateMemory vkBeginCommandBuffer
			vkBindBufferMemory vkCmdBindDescriptorSets vkCmdBindPipeline
			vkCmdDispatch vkCmdPipelineBarrier vkCreateBuffer
			vkCreateCommandPool vkCreateComputePipelines
			vkCreateDescriptorPool vkCreateDescriptorSetLayout vkCreateDevice
			vkCreateFence vkCreateInstance vkCreatePipelineLayout
			vkCreateShaderModule vkDestroyBuffer vkDestroyCommandPool
			vkDestroyDescriptorPool vkDestroyDescriptorSetLayout
			vkDestroyDevice vkDestroyFence vkDestroyInstance vkDestroyPipeline
			vkDestroyPipelineLayout vkDestroyShaderModule vkEndCommandBuffer
			vkEnumerateDeviceExtensionProperties vkEnumerateInstanceExtensionProperties
			vkEnumeratePhysicalDevices vkFreeMemory
			vkGetBufferMemoryRequirements vkGetDeviceProcAddr vkGetDeviceQueue
			vkGetPhysicalDeviceFeatures vkGetPhysicalDeviceMemoryProperties vkGetPhysicalDeviceProperties
			vkGetPhysicalDeviceQueueFamilyProperties vkMapMemory vkQueueSubmit vkResetDescriptorPool vkResetFences
			vkUnmapMemory vkUpdateDescriptorSets vkWaitForFences`,
	},
	"hash": {
		0: `fnv64 of`,
	},
	"internal/cpu": {
		// The queries, and the intrinsics of both architectures
		// (docs/hwcrypto.md).
		0: `aes clmul sha1 sha2 sha3 sha512 vaes vclmul avx512 avx2 bmi2 adx
			aesenc256 aesenclast256 aesenc512 aesenclast512 clmul256 clmul512 mul32_256 mul32_512
			aesd aesdec aesdeclast aese aesenc aesenclast aesimc
			aeskeygenassist aesmc bcax clmul64 eor3 rax1 sha1c sha1h sha1m
			sha1msg1 sha1msg2 sha1nexte sha1p sha1rnds4 sha1su0 sha1su1
			sha256h sha256h2 sha256msg1 sha256msg2 sha256rnds2 sha256su0
			sha256su1 sha512h sha512h2 sha512su0 sha512su1 xar
			sha512rnds2 sha512msg1 sha512msg2`,
	},
	"internal/ct": {
		// Memcheck's marks, nothing outside TestCtValgrind's build
		// (docs/assurance.md).
		0: `defined poison undefined unpoison`,
	},
	"io": {
		0: `describe temporary`,
	},
	"js": {
		// globalThis reaches all the page can (docs/js.md); a value
		// handed over is used for free.
		CapFFI: `js_global`,
		0: `dup js_array js_bool js_byte_len js_bytes js_call js_copy_bytes
			js_f64 js_get js_index js_kind js_new js_null js_number js_push
			js_set js_string js_text js_truth js_undefined live_values release
			forget take promise_new resolve reject func_new func_value func_free
			js_events js_next js_unlisten run`,
	},
	"linalg/blas": {
		// BLAS and LAPACK compute on the memory they are given and
		// reach nothing else (docs/numerics.md).
		0: `cblas_dgemm cblas_dgemv cblas_sgemm cblas_sgemv dgeev_ dgetrf_
			dgetrs_ dsyev_`,
	},
	"math": {
		0: `abs acos acosh asin asinh atan atan2 atanh cbrt ceil copysign
			cos cosh exp exp2 expm1 floor fma fmax fmin fmod hypot inf
			leading_zeros log log10 log1p log2 nan popcount pow round sin
			sinh sqrt tan tanh trailing_zeros trunc`,
	},
	"math/random": {
		CapRandom: `entropy`,
		0:         `Rng.next seed`,
	},
	"net": {
		CapNet: `listen dial dial_until bind_udp lookup`,
		0: `Conn.close Conn.close_write Conn.read Conn.set_stop Conn.write
			Listener.accept Listener.addr Listener.set_stop Udp.addr
			Udp.close Udp.recv_from Udp.send_to Udp.set_stop
			errno_addr_in_use`,
	},
	"os": {
		CapFS: `open open_with create append read_file write_file remove stat
			lstat set_modified symlink read_link hard_link truncate chown
			lchown mkfifo mkdir_new sync_dir list_dir read_dir_raw mkdir
			chmod rmdir rename cwd chdir`,
		CapEnv:     `env`,
		CapProcess: `kill notify`,
		CapRandom:  `entropy`,
		0: `File.close File.datasync File.flock File.read File.read_all
			File.read_at File.seek File.set_stop File.stat File.sync
			File.truncate File.write File.write_at args exit pause_ns pid
			stderr stdin stdout`,
	},
	"os/process": {
		// Command.start is written over rt_spawn, and is computed: a
		// stream may name a file (Stdio's path), which is fs.
		CapProcess: `rt_spawn`,
		// A pipe and a descriptor are no name.
		0: `Child.kill Child.pid Child.signal Child.stderr Child.stdin
			Child.stdout Child.wait rt_fd rt_file rt_pipe`,
	},
	"os/pty": {
		CapProcess: `rt_spawn`,
		0:          `rt_kill rt_name rt_open rt_read rt_wait`,
	},
	"os/term": {
		CapProcess: `window_changes`,
		0: `fd rt_get_attrs rt_get_size rt_isatty rt_make_raw rt_set_attrs
			rt_set_echo rt_set_size`,
	},
	"prelude": {
		0: `Simd.load Simd.store Simd.load_first Simd.store_first Mask.prefix List.clear List.contains List.extend List.filled List.get
			List.index_of List.len List.map List.pop List.push List.push_within List.remove
			List.sort List.swap List.with_capacity Map.clear Map.contains
			Map.get Map.insert Map.keys Map.len Map.remove Map.update
			Map.upsert Map.values Map.with_capacity Mask.all Mask.any
			Mask.bitand Mask.bitnot Mask.bitor Mask.bits Mask.bitxor
			Mask.choose Mask.count Mask.equals Mask.first Mask.format
			Mask.splat Result.wrap Error.cause Simd.add Simd.bitand Simd.bitnot
			Simd.bitor Simd.bitxor Simd.checked_add Simd.checked_mul
			Simd.checked_sub Simd.div Simd.eq Simd.equals Simd.format
			Simd.ge Simd.gt Simd.le Simd.lt Simd.mul Simd.ne Simd.neg
			Simd.saturate Simd.saturating_add Simd.saturating_sub Simd.shl
			Simd.shr Simd.splat Simd.sub Simd.truncate Simd.wrapping_add
			Simd.wrapping_mul Simd.wrapping_sub Simd.abs Simd.ceil
			Simd.floor Simd.fma Simd.max Simd.min Simd.reduce_max
			Simd.reduce_min Simd.reduce_sum Simd.reverse Simd.round
			Simd.sqrt Simd.trunc assert close declassify drop
			eprint eprintln panic print println replace string.as_bytes
			string.copy_within string.get string.push string.push_byte
			string.push_bytes string.push_repeat string.push_rune
			string.remove_front string.reserve string.truncate swap`,
	},
	"runtime": {
		CapFS: `start_cpu_profile write_heap_profile`,
		// dx_context_switch, dx_context_margin and dx_context_state: a
		// freestanding build's, the runtime's words for the running stack
		// switched with a program's own stacks, its margin, and a
		// context's roots and cells (#1057); they name nothing of the
		// system; dx_panic_interrupt, an interrupt's panic, tells the host
		// (#2447); dx_interrupt_enter and dx_interrupt_leave swap the
		// running stack's limit around an interrupt's handler (#2447);
		// dx_stack_register and dx_stack_unregister keep the runtime's
		// table of the stacks an interrupt's panic zeroes (#2447).
		0: `collect_cycles dump_tasks dx_context_margin dx_context_state
			dx_context_switch dx_context_switch_irq dx_interrupt_enter dx_interrupt_leave dx_panic_interrupt dx_stack_register dx_stack_unregister is_main_thread live_boxes main_thread
			main_thread_get stack_remaining stop_cpu_profile with_stack
			with_stack_get`,
	},
	"runtime/sim": {
		0: `buggify heal_all host_enter host_leave set_disk set_latency
			set_net_faults set_partition`,
	},
	"runtime/switch": {
		// The interrupt's and the timer's entries and the switch's
		// helpers: the core's own timer and registers, on a
		// freestanding target, and nothing a capability names (#1455);
		// split_now moves thread mode to the process stack, the
		// interrupt keeping the main one (#2447).
		0: `PendSV_Handler SysTick_Handler address irq_off irq_on
			split_now timer_entry timer_start timer_stop`,
	},
	"slices": {
		0: `copy fill`,
	},
	"strings": {
		0: `Fields.count Fields.next ascii_lower ascii_upper common_prefix
			contains ends_with fields from_bytes index join last_index
			parse_bf16 parse_f16 parse_f32 parse_float parse_int
			parse_int_base repeat replace split
			starts_with to_bytes trim_space`,
	},
	"context": {
		// A context's node in the runtime's tree, as a task scope's.
		0: `Node.cancel Node.expire_at Node.reason Node.stop child root`,
	},
	"sync": {
		0: `AtomicInt.cell Frozen.get Mutex.get Mutex.lock Mutex.swap WaitGroup.add
			WaitGroup.done WaitGroup.wait atomic frozen mutex wait_group`,
	},
	"task": {
		// Starting a task in a scope is free, as spawn is.
		0: `Node.cancel Node.deadline Node.end Node.expire_at Node.holds_current Node.reason
			Node.shorten Node.stop cancelled cell current done in_scope launch lift node`,
	},
	"time": {
		// now is the monotonic clock, a timer: none.
		CapClock: `local_offset unix_nanos`,
		0:        `now sleep_ns sleep_or_ns timer_start timer_stop`,
	},
	"ui": {
		// Edits the document under the mount it is given, which came
		// through std/js's global, charged ffi; the list it reads is
		// the program's own. mark_rendered, frame_since and
		// ring_at_frame keep a mark for that mount until its next
		// animation frame, and ring the loop's own bell then. The
		// listeners and the records hear the mount's and the window's
		// events and queue them for the loop, as the program's own
		// listeners did through std/js. element_after_patch queues what
		// ui.focus, blur and scroll_into_view ask of an element of the
		// mount's document, done when the next patch is applied.
		// adopt_ops walks the nodes under the mount, ui.hydrate's,
		// splitting texts and adding an empty one where the view has it;
		// replay_adopted sends the input and change events of the fields
		// under it that the person changed before.
		0: `adopt_ops apply_ops element_after_patch frame_since listen_events listen_moved listen_window_events mark_rendered next_seq put_moved
			record_at record_path_at record_path_len record_seq record_take record_text replay_adopted ring_at_frame stop_listening`,
	},
	"units": {
		// name is a constant string the checker computes.
		0: `name`,
	},
	"volatile": {
		0: `read write`,
	},
	"web": {
		// The page's fetch and WebSocket, through web_wasi.js and
		// websocket_wasi.js: starting one reaches the network; the rest
		// only touch what it started.
		CapNet: `web_start ws_open`,
		// web_base is the page's address, which a relative URL is made
		// absolute against.
		0: `web_abort web_base web_wait ws_abort_open ws_close ws_closed ws_free
			ws_next ws_opened ws_ready ws_send_bytes ws_send_text ws_wake`,
	},
}

var (
	stdRootsOnce sync.Once
	stdRootsMap  map[string]Cap
)

// stdRootIndex returns the roots table by "path:name".
func stdRootIndex() map[string]Cap {
	stdRootsOnce.Do(func() {
		stdRootsMap = map[string]Cap{}
		for pkg, rows := range stdRoots {
			for set, names := range rows {
				for _, n := range strings.Fields(names) {
					stdRootsMap[pkg+":"+n] = set
				}
			}
		}
	})
	return stdRootsMap
}
